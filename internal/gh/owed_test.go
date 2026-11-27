package gh

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func decodeResult(t *testing.T, s string) searchResult {
	t.Helper()
	var r searchResult
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

const assignedIssue = `{
  "number": 105, "title": "Create Consent Form",
  "html_url": "https://github.com/CoBrALab/CPPQ/issues/105",
  "repository_url": "https://api.github.com/repos/CoBrALab/CPPQ",
  "created_at": "2026-10-30T14:00:00Z", "updated_at": "2026-11-20T09:00:00Z"
}`

func TestOwedItemForAssignedIssue(t *testing.T) {
	got, _ := owedItem(decodeResult(t, assignedIssue), "assigned", defaultGroups())
	want := item{
		Type: "item", ID: "open:CoBrALab/CPPQ#105", Key: "CoBrALab/CPPQ#105", Group: "needs-you",
		Label: "assigned", Ref: "CPPQ#105", Title: "Create Consent Form",
		URL: "https://github.com/CoBrALab/CPPQ/issues/105", UpdatedAt: "2026-10-30T14:00:00Z",
		Persistent: true,
		Task: task{
			Title: "Create Consent Form (CPPQ#105)", Category: "work", Tags: []string{"gh"},
			Note:    "https://github.com/CoBrALab/CPPQ/issues/105",
			Project: &project{Key: "CoBrALab/CPPQ", Name: "CPPQ"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("owedItem =\n%+v\nwant\n%+v", got, want)
	}
}

func TestOwedItemByKind(t *testing.T) {
	r := decodeResult(t, `{"number":7,"title":"x","html_url":"https://github.com/o/r/pull/7","repository_url":"https://api.github.com/repos/o/r","created_at":"2026-01-01T00:00:00Z"}`)
	for _, c := range []struct{ kind, group, label, title string }{
		{"review_requested", "needs-you", "review", "Review: x (r#7)"},
		{"authored_prs", "your-stuff", "author", "x (r#7)"},
		{"authored_issues", "your-stuff", "author", "x (r#7)"},
	} {
		got, ok := owedItem(r, c.kind, defaultGroups())
		if !ok || got.Group != c.group || got.Label != c.label || got.Task.Title != c.title {
			t.Errorf("%s: ok %v group %q label %q title %q; want %q %q %q", c.kind, ok, got.Group, got.Label, got.Task.Title, c.group, c.label, c.title)
		}
	}
}

func TestOwedItemSkipsOddRepositoryURLs(t *testing.T) {
	for _, u := range []string{"https://evil.example/repos/o/r", "https://api.github.com/repos/o", "https://api.github.com/repos/o/r/x", ""} {
		r := decodeResult(t, `{"number":7,"title":"x","repository_url":"`+u+`"}`)
		if _, ok := owedItem(r, "assigned", defaultGroups()); ok {
			t.Errorf("repository_url %q accepted", u)
		}
	}
}

const (
	qAssigned  = "is:open archived:false assignee:@me"
	qReview    = "is:open is:pr archived:false user-review-requested:@me"
	qMyPRs     = "is:open is:pr archived:false author:@me"
	qMyIssues  = "is:open is:issue archived:false author:@me"
	noteThread = `{"id":"9","reason":"subscribed","updated_at":"2026-11-27T10:00:00Z","subject":{"title":"n","url":"https://api.github.com/repos/o/r/issues/9"},"repository":{"name":"r","full_name":"o/r"}}`
)

func result(n int, repo string) string {
	return fmt.Sprintf(`{"number":%d,"title":"t%d","html_url":"https://github.com/%s/issues/%d","repository_url":"https://api.github.com/repos/%s","created_at":"2026-01-01T00:00:00Z"}`, n, n, repo, n, repo)
}

// fakeAPI serves notifications and searches. search maps a query to its
// pages of results; page 2 is linked from page 1.
func fakeAPI(t *testing.T, notes string, search map[string][]string) (*httptest.Server, *[]string) {
	t.Helper()
	var srv *httptest.Server
	srv, log := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/notifications":
			w.Write([]byte("[" + notes + "]"))
		case "/search/issues":
			pages := search[r.URL.Query().Get("q")]
			page := 0
			if r.URL.Query().Get("page") == "2" {
				page = 1
			}
			if page+1 < len(pages) {
				w.Header().Set("Link", `<`+srv.URL+`/search/issues?q=`+url.QueryEscape(r.URL.Query().Get("q"))+`&per_page=100&page=2>; rel="next"`)
			}
			body := ""
			if page < len(pages) {
				body = pages[page]
			}
			fmt.Fprintf(w, `{"total_count":0,"incomplete_results":false,"items":[%s]}`, body)
		default:
			w.WriteHeader(404)
		}
	}, true)
	return srv, log
}

func TestInboxListsOwedWork(t *testing.T) {
	srv, log := fakeAPI(t, noteThread, map[string][]string{
		qAssigned: {result(1, "o/a"), result(2, "o/a")},
		qReview:   {result(3, "o/b")},
		qMyPRs:    {result(4, "o/c")},
		qMyIssues: {result(5, "o/d")},
	})
	code, out, errs := run(t, srv, "inbox")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errs)
	}
	ids, _ := items(out)
	if got := strings.Join(ids, " "); got != "9 open:o/a#1 open:o/a#2 open:o/b#3 open:o/c#4 open:o/d#5" {
		t.Fatalf("items = %s", got)
	}
	searches := 0
	for _, l := range *log {
		if strings.Contains(l, "/search/issues") {
			searches++
		}
	}
	if searches != 5 { // four queries, one of them two pages
		t.Fatalf("%d search requests, want 5:\n%s", searches, strings.Join(*log, "\n"))
	}
}

func searchCount(log []string) int {
	n := 0
	for _, l := range log {
		if strings.Contains(l, "/search/issues") {
			n++
		}
	}
	return n
}

// runAt is run with the clock at now.
func runAt(t *testing.T, srv *httptest.Server, now time.Time, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Run(args, Options{Stdout: &out, Stderr: &errb, API: srv.URL, Now: func() time.Time { return now }})
	return code, out.String(), errb.String()
}

func TestInboxCachesSearches(t *testing.T) {
	srv, log := fakeAPI(t, noteThread, map[string][]string{qAssigned: {result(1, "o/a")}})
	t0 := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

	_, out1, _ := runAt(t, srv, t0, "inbox")
	if n := searchCount(*log); n != 4 {
		t.Fatalf("first run: %d searches, want 4", n)
	}
	_, out2, _ := runAt(t, srv, t0.Add(299*time.Second), "inbox")
	if n := searchCount(*log); n != 4 {
		t.Fatalf("within owed_poll_s: %d searches in all, want still 4", n)
	}
	if ids1, _ := items(out1); strings.Join(ids1, " ") != func() string { ids2, _ := items(out2); return strings.Join(ids2, " ") }() {
		t.Fatalf("cached run lists different items:\n%s\n%s", out1, out2)
	}
	runAt(t, srv, t0.Add(300*time.Second), "inbox")
	if n := searchCount(*log); n != 8 {
		t.Fatalf("after owed_poll_s: %d searches in all, want 8", n)
	}
}

func TestInboxSurvivesSearchFailures(t *testing.T) {
	failing := false
	var srv *httptest.Server
	srv, _ = fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/notifications":
			w.Write([]byte("[" + noteThread + "]"))
		case failing:
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(http.StatusForbidden)
		case r.URL.Query().Get("q") == qAssigned:
			fmt.Fprintf(w, `{"items":[%s]}`, result(1, "o/a"))
		default:
			w.Write([]byte(`{"items":[]}`))
		}
	}, true)
	t0 := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

	// No cache yet: notifications only, and a reason on stderr.
	failing = true
	code, out, errs := runAt(t, srv, t0, "inbox")
	if ids, last := items(out); code != 0 || strings.Join(ids, " ") != "9" || !strings.Contains(last, `"type":"end"`) || !strings.Contains(errs, "403") {
		t.Fatalf("no cache: exit %d, items %v, last %s, stderr %q; want 0, [9], end, a 403 on stderr", code, ids, last, errs)
	}

	// A good search fills the cache; a later failing one uses it, stale.
	failing = false
	runAt(t, srv, t0.Add(time.Hour), "inbox")
	failing = true
	code, out, _ = runAt(t, srv, t0.Add(3*time.Hour), "inbox")
	if ids, _ := items(out); code != 0 || strings.Join(ids, " ") != "9 open:o/a#1" {
		t.Fatalf("stale cache: exit %d, items %v; want 0, [9 open:o/a#1]", code, ids)
	}
}

func writeConfig(t *testing.T, body string) {
	t.Helper()
	dir := filepath.Join(os.Getenv("DKT_CONFIG_DIR"), "plugins", "gh")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestOwedConfig(t *testing.T) {
	t0 := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	all := map[string][]string{qAssigned: {result(1, "o/a")}, qMyPRs: {result(4, "o/c")}}

	srv, log := fakeAPI(t, noteThread, all)
	writeConfig(t, "owed = []\n")
	_, out, _ := runAt(t, srv, t0, "inbox")
	if ids, _ := items(out); searchCount(*log) != 0 || strings.Join(ids, " ") != "9" {
		t.Fatalf("owed = []: %d searches, items %v; want none, [9]", searchCount(*log), ids)
	}

	srv, log = fakeAPI(t, noteThread, all)
	writeConfig(t, "owed = [\"authored_prs\"]\nowed_poll_s = 60\n")
	_, out, _ = runAt(t, srv, t0, "inbox")
	if ids, _ := items(out); searchCount(*log) != 1 || strings.Join(ids, " ") != "9 open:o/c#4" {
		t.Fatalf("owed = [authored_prs]: %d searches, items %v; want 1, [9 open:o/c#4]", searchCount(*log), ids)
	}
	runAt(t, srv, t0.Add(60*time.Second), "inbox")
	if n := searchCount(*log); n != 2 {
		t.Fatalf("owed_poll_s = 60: %d searches after 60 s, want 2", n)
	}

	writeConfig(t, "owed = [\"assigned\", \"everything\"]\n")
	if code, out, _ := runAt(t, srv, t0, "inbox"); code != 1 || !strings.Contains(out, "everything") {
		t.Fatalf("unknown owed list: exit %d, out %s; want an error naming it", code, out)
	}
}

func TestChangingOwedListsSkipsTheCache(t *testing.T) {
	t0 := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	srv, log := fakeAPI(t, noteThread, map[string][]string{qAssigned: {result(1, "o/a")}, qMyPRs: {result(4, "o/c")}})
	writeConfig(t, "owed = [\"assigned\"]\n")
	runAt(t, srv, t0, "inbox")
	writeConfig(t, "owed = [\"assigned\", \"authored_prs\"]\n")
	_, out, _ := runAt(t, srv, t0.Add(time.Second), "inbox")
	if ids, _ := items(out); strings.Join(ids, " ") != "9 open:o/a#1 open:o/c#4" || searchCount(*log) != 3 {
		t.Fatalf("items %v after %d searches; want the new list searched at once", ids, searchCount(*log))
	}
}

func TestWarnsWhenSearchIsCutShort(t *testing.T) {
	srv, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/notifications" {
			w.Write([]byte("[]"))
			return
		}
		if r.URL.Query().Get("q") == qMyIssues {
			fmt.Fprintf(w, `{"total_count":1500,"items":[%s]}`, result(5, "o/d"))
			return
		}
		w.Write([]byte(`{"total_count":0,"items":[]}`))
	}, true)
	code, _, errs := run(t, srv, "inbox")
	if code != 0 || !strings.Contains(errs, "authored_issues") || !strings.Contains(errs, "1500") {
		t.Fatalf("exit %d, stderr %q; want 0 and a warning naming authored_issues and 1500", code, errs)
	}
}
