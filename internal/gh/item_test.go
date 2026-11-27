package gh

import (
	"encoding/json"
	"reflect"
	"testing"
)

// note decodes one notification as the GitHub API sends it.
func note(t *testing.T, s string) notification {
	t.Helper()
	var n notification
	if err := json.Unmarshal([]byte(s), &n); err != nil {
		t.Fatal(err)
	}
	return n
}

const prReview = `{
  "id": "27411703286", "unread": true, "reason": "review_requested",
  "updated_at": "2026-11-27T11:02:00Z",
  "subject": {"title": "fix motion correction", "type": "PullRequest",
    "url": "https://api.github.com/repos/CoBrALab/RABIES/pulls/533",
    "latest_comment_url": "https://api.github.com/repos/CoBrALab/RABIES/pulls/533"},
  "repository": {"name": "RABIES", "full_name": "CoBrALab/RABIES",
    "html_url": "https://github.com/CoBrALab/RABIES"}
}`

func TestItemForPullRequestReview(t *testing.T) {
	got := toItem(note(t, prReview), defaultGroups())
	want := item{
		Type: "item", ID: "27411703286", Key: "CoBrALab/RABIES#533", Group: "needs-you",
		Label: "review", Ref: "RABIES#533", Title: "fix motion correction",
		URL: "https://github.com/CoBrALab/RABIES/pull/533", UpdatedAt: "2026-11-27T11:02:00Z",
		Task: task{
			Title: "Review: fix motion correction (RABIES#533)", Category: "work", Tags: []string{"gh"},
			Note:    "https://github.com/CoBrALab/RABIES/pull/533",
			Project: &project{Key: "CoBrALab/RABIES", Name: "RABIES"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("toItem =\n%+v\nwant\n%+v", got, want)
	}
}

const release = `{
  "id": "100", "reason": "subscribed", "updated_at": "2026-11-26T09:00:00Z",
  "subject": {"title": "v0.5.2", "type": "Release",
    "url": "https://api.github.com/repos/CoBrALab/RABIES/releases/181818"},
  "repository": {"name": "RABIES", "full_name": "CoBrALab/RABIES",
    "html_url": "https://github.com/CoBrALab/RABIES"}
}`

func TestItemForRelease(t *testing.T) {
	got := toItem(note(t, release), defaultGroups())
	if got.Key != "CoBrALab/RABIES@release/181818" || got.Ref != "RABIES" ||
		got.URL != "https://github.com/CoBrALab/RABIES" || got.Group != "fyi" || got.Label != "subscribed" ||
		got.Task.Title != "v0.5.2 (RABIES)" || got.Task.Note != "https://github.com/CoBrALab/RABIES" {
		t.Fatalf("toItem = %+v", got)
	}
}

func TestItemWithoutSubjectURL(t *testing.T) {
	n := note(t, `{
  "id": "555", "reason": "security_alert", "updated_at": "2026-11-26T09:00:00Z",
  "subject": {"title": "Potential vulnerability in lodash", "type": "RepositoryVulnerabilityAlert", "url": null},
  "repository": {"name": "site", "full_name": "me/site", "html_url": "https://github.com/me/site"}
}`)
	got := toItem(n, defaultGroups())
	if got.Key != "thread/555" || got.Ref != "site" || got.URL != "https://github.com/me/site" ||
		got.Label != "security" || got.Task.Title != "Potential vulnerability in lodash (site)" {
		t.Fatalf("toItem = %+v", got)
	}
}

func TestItemGroupLabelAndTitleByReason(t *testing.T) {
	custom := []groupConf{{Name: "Do now!", Reasons: []string{"review_requested"}}, {Name: "Rest"}}
	catchAllInMiddle := []groupConf{{Name: "Everything"}, {Name: "Builds", Reasons: []string{"ci_activity"}}}
	for _, c := range []struct {
		reason              string
		groups              []groupConf
		group, label, title string
	}{
		{"review_requested", defaultGroups(), "needs-you", "review", "Review: x (r#1)"},
		{"assign", defaultGroups(), "needs-you", "assigned", "x (r#1)"},
		{"mention", defaultGroups(), "needs-you", "mention", "Reply: x (r#1)"},
		{"team_mention", defaultGroups(), "needs-you", "mention", "Reply: x (r#1)"},
		{"author", defaultGroups(), "your-stuff", "author", "x (r#1)"},
		{"ci_activity", defaultGroups(), "ci", "ci", "x (r#1)"},
		{"subscribed", defaultGroups(), "fyi", "subscribed", "x (r#1)"},
		{"something_new", defaultGroups(), "fyi", "something_new", "x (r#1)"},
		{"review_requested", custom, "do-now", "review", "Review: x (r#1)"},
		{"mention", custom, "rest", "mention", "Reply: x (r#1)"},
		{"mention", catchAllInMiddle, "everything", "mention", "Reply: x (r#1)"},
		{"ci_activity", catchAllInMiddle, "builds", "ci", "x (r#1)"},
	} {
		n := note(t, `{"id":"1","reason":"`+c.reason+`","subject":{"title":"x","url":"https://api.github.com/repos/o/r/issues/1"},"repository":{"name":"r","full_name":"o/r"}}`)
		got := toItem(n, c.groups)
		if got.Group != c.group || got.Label != c.label || got.Task.Title != c.title || got.URL != "https://github.com/o/r/issues/1" {
			t.Errorf("%s: group %q label %q title %q url %q; want %q %q %q", c.reason, got.Group, got.Label, got.Task.Title, got.URL, c.group, c.label, c.title)
		}
	}
}
