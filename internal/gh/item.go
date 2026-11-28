package gh

import (
	"regexp"
	"strings"
)

// notification is the part of a GitHub notification thread that dkt-gh uses.
type notification struct {
	ID        string `json:"id"`
	Reason    string `json:"reason"`
	UpdatedAt string `json:"updated_at"`
	Subject   struct {
		Title string `json:"title"`
		Type  string `json:"type"`
		URL   string `json:"url"`
	} `json:"subject"`
	Repository struct {
		Name     string `json:"name"`
		FullName string `json:"full_name"`
		HTMLURL  string `json:"html_url"`
	} `json:"repository"`
}

// item is an `item` message of dkt's plugin protocol.
type item struct {
	Type       string `json:"type"`
	ID         string `json:"id"`
	Key        string `json:"key"`
	Group      string `json:"group"`
	Label      string `json:"label"`
	Ref        string `json:"ref"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	UpdatedAt  string `json:"updated_at"`
	Persistent bool   `json:"persistent,omitempty"` // owed: listed while it's open
	Task       task   `json:"task"`
}

type task struct {
	Title    string   `json:"title"`
	Category string   `json:"category"`
	Tags     []string `json:"tags"`
	Note     string   `json:"note,omitempty"`
	Project  *project `json:"project,omitempty"`
}

type project struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// groupConf is one inbox group and the notification reasons it holds.
type groupConf struct {
	Name    string   `toml:"name"`
	Reasons []string `toml:"reasons"`
}

func defaultGroups() []groupConf {
	return []groupConf{
		{Name: "Needs you", Reasons: []string{"review_requested", "assign", "mention", "team_mention"}},
		{Name: "Your stuff", Reasons: []string{"author", "comment"}},
		{Name: "FYI"},
		{Name: "CI", Reasons: []string{"ci_activity"}},
	}
}

// groupID is a group's ID in the protocol: its name, lowercased, with
// dashes for anything that isn't a letter or digit.
func groupID(name string) string {
	return strings.Trim(nonWord.ReplaceAllString(strings.ToLower(name), "-"), "-")
}

var nonWord = regexp.MustCompile(`[^a-z0-9]+`)

// subjectURL matches an API subject URL for an issue, PR or discussion.
var subjectURL = regexp.MustCompile(`^https://api\.github\.com/repos/([^/]+/[^/]+)/(issues|pulls|discussions)/(\d+)$`)

// releaseURL matches an API subject URL for a release.
var releaseURL = regexp.MustCompile(`^https://api\.github\.com/repos/([^/]+/[^/]+)/releases/(\d+)$`)

func toItem(n notification, groups []groupConf) item {
	repo := n.Repository
	it := item{
		Type: "item", ID: n.ID, Label: label(n.Reason), Title: n.Subject.Title, UpdatedAt: n.UpdatedAt,
		Group: groupFor(n.Reason, groups),
	}
	if m := subjectURL.FindStringSubmatch(n.Subject.URL); m != nil {
		kind := map[string]string{"issues": "issues", "pulls": "pull", "discussions": "discussions"}[m[2]]
		it.Key = m[1] + "#" + m[3]
		it.Ref = repo.Name + "#" + m[3]
		it.URL = "https://github.com/" + m[1] + "/" + kind + "/" + m[3]
	} else if m := releaseURL.FindStringSubmatch(n.Subject.URL); m != nil {
		it.Key = m[1] + "@release/" + m[2]
		it.Ref, it.URL = repo.Name, repo.HTMLURL // a release ID doesn't give its web page
	} else {
		it.Key = "thread/" + n.ID // e.g. Dependabot alerts: no subject to link by
		it.Ref, it.URL = repo.Name, repo.HTMLURL
	}
	it.Task = task{
		Title:    verb(n.Reason) + n.Subject.Title + " (" + it.Ref + ")",
		Category: "work", Tags: []string{"gh"}, Note: it.URL,
		Project: &project{Key: repo.FullName, Name: repo.Name},
	}
	return it
}

// groupFor is the group a reason belongs in. Reasons no group lists go in
// the first group that lists no reasons, or else in the last group.
func groupFor(reason string, groups []groupConf) string {
	catchAll := groups[len(groups)-1]
	found := false
	for _, g := range groups {
		if len(g.Reasons) == 0 && !found {
			catchAll, found = g, true
		}
		for _, r := range g.Reasons {
			if r == reason {
				return groupID(g.Name)
			}
		}
	}
	return groupID(catchAll.Name)
}

var labels = map[string]string{
	"review_requested": "review", "assign": "assigned", "team_mention": "mention",
	"security_alert": "security", "ci_activity": "ci", "state_change": "state",
	"approval_requested": "approval",
}

// label is the short form of a notification reason.
func label(reason string) string {
	if l, ok := labels[reason]; ok {
		return l
	}
	return reason
}

// verb starts a suggested task title by what the reason asks of you.
func verb(reason string) string {
	switch reason {
	case "review_requested":
		return "Review: "
	case "mention", "team_mention":
		return "Reply: "
	}
	return ""
}
