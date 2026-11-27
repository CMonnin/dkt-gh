// Package gh is dkt-gh: a dkt inbox plugin for GitHub notifications. It
// speaks dkt's plugin protocol (docs/reference/plugin-protocol.md in dkt).
package gh

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Version is set at build time with -ldflags "-X ...gh.Version=v1.2.3".
var Version = "dev"

// Options are what Run needs from outside.
type Options struct {
	Stdout, Stderr io.Writer
	API            string           // GitHub API base URL, e.g. https://api.github.com
	Now            func() time.Time // nil: time.Now
}

// Run runs one dkt-gh command and returns its exit code.
func Run(args []string, o Options) int {
	if len(args) == 0 {
		fmt.Fprintln(o.Stderr, usage)
		return 2
	}
	if args[0] == "version" {
		fmt.Fprintln(o.Stdout, "dkt-gh", Version)
		return 0
	}
	c := &client{api: o.API, token: token(), http: &http.Client{Timeout: 10 * time.Second}}
	switch args[0] {
	case "inbox":
		fs := flag.NewFlagSet("inbox", flag.ContinueOnError)
		fs.SetOutput(o.Stderr)
		cursor := fs.String("cursor", "", "ETag from the last run")
		if fs.Parse(args[1:]) != nil {
			return 2
		}
		return inbox(c, o, *cursor)
	case "act":
		if len(args) != 3 || !threadID.MatchString(args[1]) || (args[2] != "d" && args[2] != "u") {
			break
		}
		if args[2] == "u" {
			if err := c.call("DELETE", "/notifications/threads/"+args[1]+"/subscription"); err != nil {
				return fail(o, err)
			}
		}
		return markDone(c, o, args[1])
	case "linked":
		if len(args) != 3 || !threadID.MatchString(args[1]) {
			break
		}
		return markDone(c, o, args[1]) // handled in dkt: done on GitHub
	}
	fmt.Fprintln(o.Stderr, usage)
	return 2
}

const usage = `usage: dkt-gh inbox [--cursor C] | act <id> d|u | linked <id> <task-id> | version`

func inbox(c *client, o Options, cursor string) int {
	enc := json.NewEncoder(o.Stdout)
	enc.SetEscapeHTML(false)
	enc.Encode(struct {
		Type   string `json:"type"`
		API    int    `json:"api"`
		Plugin string `json:"plugin"`
		Stream bool   `json:"stream"`
	}{"hello", 1, "gh", false})

	cfg, err := loadConfig()
	if err != nil {
		return failInbox(o, enc, err)
	}
	groups := cfg.Groups
	if c.token == "" {
		return failInbox(o, enc, errNotLoggedIn)
	}
	var notes []notification
	var first http.Header
	for next := c.api + "/notifications?per_page=50"; next != ""; {
		etag := ""
		if first == nil {
			etag = cursor
		}
		resp, err := c.do("GET", next, etag)
		if err != nil {
			return failInbox(o, enc, err)
		}
		if resp.StatusCode == http.StatusNotModified {
			resp.Body.Close()
			poll, _ := strconv.Atoi(resp.Header.Get("X-Poll-Interval"))
			enc.Encode(struct {
				Type      string `json:"type"`
				PollAfter int    `json:"poll_after_s"`
			}{"unchanged", poll})
			return 0
		}
		if err := statusErr(resp); err != nil {
			resp.Body.Close()
			return failInbox(o, enc, err)
		}
		var page []notification
		err = json.NewDecoder(resp.Body).Decode(&page)
		resp.Body.Close()
		if err != nil {
			return failInbox(o, enc, err)
		}
		notes = append(notes, page...)
		if first == nil {
			first = resp.Header
		}
		next = c.nextPage(resp.Header)
	}

	type group struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	var gs []group
	for _, g := range groups {
		gs = append(gs, group{groupID(g.Name), g.Name})
	}
	enc.Encode(struct {
		Type   string  `json:"type"`
		Groups []group `json:"groups"`
	}{"groups", gs})
	type verb struct {
		Key   string `json:"key"`
		Label string `json:"label"`
	}
	type groupVerb struct {
		Key     string `json:"key"`
		Verb    string `json:"verb"`
		Label   string `json:"label"`
		Confirm bool   `json:"confirm"`
	}
	enc.Encode(struct {
		Type       string      `json:"type"`
		Verbs      []verb      `json:"verbs"`
		GroupVerbs []groupVerb `json:"group_verbs"`
	}{"verbs", []verb{{"d", "dismiss"}, {"u", "unsubscribe"}}, []groupVerb{{"D", "d", "dismiss group", true}}})
	for _, n := range notes {
		enc.Encode(toItem(n, groups))
	}
	now := time.Now
	if o.Now != nil {
		now = o.Now
	}
	owed, err := c.owed(cfg.Owed, groups, now(), cfg.OwedPoll, o.Stderr)
	if err != nil {
		return failInbox(o, enc, err)
	}
	for _, it := range owed {
		enc.Encode(it)
	}
	poll, _ := strconv.Atoi(first.Get("X-Poll-Interval"))
	enc.Encode(struct {
		Type      string `json:"type"`
		Cursor    string `json:"cursor"`
		PollAfter int    `json:"poll_after_s"`
	}{"end", first.Get("ETag"), poll})
	return 0
}

// markDone marks a notification thread done, which takes it out of the
// unread list for good.
func markDone(c *client, o Options, id string) int {
	if err := c.call("DELETE", "/notifications/threads/"+id); err != nil {
		return fail(o, err)
	}
	return 0
}

// failInbox reports err as the protocol's error message, and on stderr.
func failInbox(o Options, enc *json.Encoder, err error) int {
	enc.Encode(struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}{"error", err.Error()})
	return fail(o, err)
}

// statusErr is nil for a 2xx response, else what went wrong.
func statusErr(resp *http.Response) error {
	switch {
	case resp.StatusCode/100 == 2:
		return nil
	case resp.StatusCode == http.StatusUnauthorized:
		return errNotLoggedIn
	}
	return fmt.Errorf("GitHub API: %s", resp.Status)
}

var errNotLoggedIn = errors.New("not logged in: run `gh auth login` or set GH_TOKEN (a classic token with the notifications scope)")

// pluginDir is where dkt-gh keeps its files: $DKT_CONFIG_DIR/plugins/gh.
func pluginDir() string { return filepath.Join(os.Getenv("DKT_CONFIG_DIR"), "plugins", "gh") }

// config is $DKT_CONFIG_DIR/plugins/gh/config.toml, with defaults for
// anything missing.
type config struct {
	Groups   []groupConf
	Owed     []string
	OwedPoll time.Duration
}

func loadConfig() (config, error) {
	cfg := config{Groups: defaultGroups(), Owed: owedKinds, OwedPoll: defaultOwedPoll}
	path := filepath.Join(pluginDir(), "config.toml")
	var file struct {
		Group     []groupConf `toml:"group"`
		Owed      *[]string   `toml:"owed"`
		OwedPollS int         `toml:"owed_poll_s"`
	}
	if _, err := toml.DecodeFile(path, &file); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	if len(file.Group) > 0 {
		cfg.Groups = file.Group
	}
	if file.Owed != nil {
		for _, k := range *file.Owed {
			if owedQuery[k] == "" {
				return cfg, fmt.Errorf("%s: owed: unknown list %q (use %s)", path, k, strings.Join(owedKinds, ", "))
			}
		}
		cfg.Owed = *file.Owed
	}
	if file.OwedPollS > 0 {
		cfg.OwedPoll = time.Duration(file.OwedPollS) * time.Second
	}
	return cfg, nil
}

// token finds a GitHub token the way gh does: GH_TOKEN, GITHUB_TOKEN, then
// gh's own login. It's "" if there is none.
func token() string {
	for _, v := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if t := strings.TrimSpace(os.Getenv(v)); t != "" {
			return t
		}
	}
	out, err := exec.Command("gh", "auth", "token").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// fail reports err on stderr, where dkt reads its last line.
func fail(o Options, err error) int {
	fmt.Fprintln(o.Stderr, err)
	return 1
}

type client struct {
	api, token string
	http       *http.Client
}

// call sends a request with no body to path on the API, and checks it
// worked.
func (c *client) call(method, path string) error {
	if c.token == "" {
		return errNotLoggedIn
	}
	resp, err := c.do(method, c.api+path, "")
	if err != nil {
		return err
	}
	resp.Body.Close()
	return statusErr(resp)
}

// do sends a request to url, which must be on the API, with the token.
func (c *client) do(method, url, etag string) (*http.Response, error) {
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	return c.http.Do(req)
}

// threadID is a notification thread ID. It goes into a URL path, so
// nothing else is accepted.
var threadID = regexp.MustCompile(`^[0-9]+$`)

var linkNext = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

// nextPage is the next page's URL from a Link header, or "". It is only
// followed if it stays on the API, so the token never goes elsewhere.
func (c *client) nextPage(h http.Header) string {
	m := linkNext.FindStringSubmatch(h.Get("Link"))
	if m == nil || !strings.HasPrefix(m[1], c.api+"/") {
		return ""
	}
	return m[1]
}
