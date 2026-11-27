package gh

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"
)

var itoa = strconv.Itoa

// searchResult is the part of a /search/issues result that dkt-gh uses.
type searchResult struct {
	Number        int    `json:"number"`
	Title         string `json:"title"`
	HTMLURL       string `json:"html_url"`
	RepositoryURL string `json:"repository_url"`
	CreatedAt     string `json:"created_at"`
}

// owedReason is the notification reason each owed list stands for, so the
// group config sorts owed items too.
var owedReason = map[string]string{
	"assigned":         "assign",
	"review_requested": "review_requested",
	"authored_prs":     "author",
	"authored_issues":  "author",
}

// owedItem is an open issue or PR you owe, found by the search for kind.
// Its updated_at is its creation time, so edits don't count as activity.
// It's false for a result whose repository URL isn't a GitHub API repo.
func owedItem(r searchResult, kind string, groups []groupConf) (item, bool) {
	m := repoURL.FindStringSubmatch(r.RepositoryURL)
	if m == nil {
		return item{}, false
	}
	full, name := m[1]+"/"+m[2], m[2]
	key := full + "#" + itoa(r.Number)
	reason := owedReason[kind]
	ref := name + "#" + itoa(r.Number)
	return item{
		Type: "item", ID: "open:" + key, Key: key, Group: groupFor(reason, groups),
		Label: label(reason), Ref: ref, Title: r.Title, URL: r.HTMLURL, UpdatedAt: r.CreatedAt,
		Persistent: true,
		Task: task{
			Title: verb(reason) + r.Title + " (" + ref + ")", Category: "work", Tags: []string{"gh"},
			Note: r.HTMLURL, Project: &project{Key: full, Name: name},
		},
	}, true
}

var repoURL = regexp.MustCompile(`^https://api\.github\.com/repos/([^/]+)/([^/]+)$`)

// owedKinds are the owed lists, in the order they're searched and listed.
var owedKinds = []string{"assigned", "review_requested", "authored_prs", "authored_issues"}

var owedQuery = map[string]string{
	"assigned":         "is:open archived:false assignee:@me",
	"review_requested": "is:open is:pr archived:false user-review-requested:@me",
	"authored_prs":     "is:open is:pr archived:false author:@me",
	"authored_issues":  "is:open is:issue archived:false author:@me",
}

// found is one search result and the owed list it came from.
type found struct {
	Kind   string       `json:"kind"`
	Result searchResult `json:"result"`
}

// owedCache is plugins/gh/owed.json: the last search results.
type owedCache struct {
	FetchedAt time.Time `json:"fetched_at"`
	Kinds     []string  `json:"kinds"` // which lists were searched
	Found     []found   `json:"found"`
}

const defaultOwedPoll = 300 * time.Second

// searchCap is the most results GitHub search returns for one query.
const searchCap = 1000

// owedDue is true when the cached search results are missing, older than
// poll, or for other lists: the next owed call will search.
func owedDue(kinds []string, now time.Time, poll time.Duration) bool {
	if len(kinds) == 0 {
		return false
	}
	cache, ok := readOwedCache()
	return !ok || now.Sub(cache.FetchedAt) >= poll || !slices.Equal(cache.Kinds, kinds)
}

func readOwedCache() (owedCache, bool) {
	var cache owedCache
	b, err := os.ReadFile(filepath.Join(pluginDir(), "owed.json"))
	return cache, err == nil && json.Unmarshal(b, &cache) == nil
}

// owed returns the owed items: from the cache if it's younger than poll,
// else from new searches, which then replace the cache. If searching
// fails, it falls back to the cache however old, or to none, and warn
// says why: a failed search must not fail the poll.
func (c *client) owed(kinds []string, groups []groupConf, now time.Time, poll time.Duration, warn io.Writer) ([]item, error) {
	if len(kinds) == 0 {
		return nil, nil
	}
	cache, _ := readOwedCache()
	if !owedDue(kinds, now, poll) {
		return owedItems(cache.Found, groups), nil
	}
	fs, err := c.searchOwed(kinds, warn)
	if err != nil {
		fmt.Fprintln(warn, "owed work: search failed, using the last results:", err)
		return owedItems(cache.Found, groups), nil
	}
	cache = owedCache{FetchedAt: now, Kinds: kinds, Found: fs}
	if err := writeJSON(filepath.Join(pluginDir(), "owed.json"), cache); err != nil {
		return nil, err
	}
	return owedItems(fs, groups), nil
}

func owedItems(fs []found, groups []groupConf) []item {
	var out []item
	for _, f := range fs {
		if it, ok := owedItem(f.Result, f.Kind, groups); ok {
			out = append(out, it)
		}
	}
	return out
}

// writeJSON writes v to path atomically.
func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".owed-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// searchOwed runs the search for each kind, all pages.
func (c *client) searchOwed(kinds []string, warn io.Writer) ([]found, error) {
	var out []found
	warned := map[string]bool{}
	for _, kind := range kinds {
		for next := c.api + "/search/issues?q=" + url.QueryEscape(owedQuery[kind]) + "&per_page=100"; next != ""; {
			resp, err := c.do("GET", next, "")
			if err != nil {
				return nil, err
			}
			if err := statusErr(resp); err != nil {
				resp.Body.Close()
				return nil, err
			}
			var page struct {
				TotalCount int            `json:"total_count"`
				Items      []searchResult `json:"items"`
			}
			err = json.NewDecoder(resp.Body).Decode(&page)
			resp.Body.Close()
			if err != nil {
				return nil, err
			}
			for _, r := range page.Items {
				out = append(out, found{kind, r})
			}
			if page.TotalCount > searchCap && !warned[kind] {
				warned[kind] = true
				fmt.Fprintf(warn, "owed work: %s has %d results; search only returns the first %d\n", kind, page.TotalCount, searchCap)
			}
			next = c.nextPage(resp.Header)
		}
	}
	return out, nil
}

// merge is the inbox's items: one per key. A notification on an owed item
// keeps the thread's id, label and time, so it can still be marked done,
// and becomes persistent. Owed items without a notification follow, in
// list order; the first list to find an item wins.
func merge(notes []notification, owed []item, groups []groupConf) []item {
	isOwed := map[string]bool{}
	for _, it := range owed {
		isOwed[it.Key] = true
	}
	seen := map[string]bool{}
	var out []item
	for _, n := range notes {
		it := toItem(n, groups)
		it.Persistent = isOwed[it.Key]
		seen[it.Key] = true
		out = append(out, it)
	}
	for _, it := range owed {
		if !seen[it.Key] {
			seen[it.Key] = true
			out = append(out, it)
		}
	}
	return out
}
