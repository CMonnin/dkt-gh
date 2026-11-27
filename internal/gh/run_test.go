package gh

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// fakeGitHub serves handler as the API, records requests, and gives the
// test a token. It returns the server and the request log. Searches get
// no results, and aren't logged, unless the test uses fakeAPI.
func fakeGitHub(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *[]string) {
	return fakeServer(t, handler, false)
}

func fakeServer(t *testing.T, handler http.HandlerFunc, searches bool) (*httptest.Server, *[]string) {
	t.Helper()
	var log []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !searches && r.URL.Path == "/search/issues" {
			w.Write([]byte(`{"total_count":0,"incomplete_results":false,"items":[]}`))
			return
		}
		log = append(log, r.Method+" "+r.URL.RequestURI()+" auth="+r.Header.Get("Authorization")+" inm="+r.Header.Get("If-None-Match"))
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("GH_TOKEN", "tok")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("DKT_CONFIG_DIR", t.TempDir())
	return srv, &log
}

func run(t *testing.T, srv *httptest.Server, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = Run(args, Options{Stdout: &out, Stderr: &errb, API: srv.URL})
	return code, out.String(), errb.String()
}

func TestInboxOnePage(t *testing.T) {
	srv, log := fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"50a7"`)
		w.Header().Set("X-Poll-Interval", "60")
		w.Write([]byte("[" + prReview + "]"))
	})
	code, out, errs := run(t, srv, "inbox")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errs)
	}
	want := `{"type":"hello","api":1,"plugin":"gh","stream":false}
{"type":"groups","groups":[{"id":"needs-you","name":"Needs you"},{"id":"your-stuff","name":"Your stuff"},{"id":"fyi","name":"FYI"},{"id":"ci","name":"CI"}]}
{"type":"verbs","verbs":[{"key":"d","label":"dismiss"},{"key":"u","label":"unsubscribe"}],"group_verbs":[{"key":"D","verb":"d","label":"dismiss group","confirm":true}]}
{"type":"item","id":"27411703286","key":"CoBrALab/RABIES#533","group":"needs-you","label":"review","ref":"RABIES#533","title":"fix motion correction","url":"https://github.com/CoBrALab/RABIES/pull/533","updated_at":"2026-11-27T11:02:00Z","task":{"title":"Review: fix motion correction (RABIES#533)","category":"work","tags":["gh"],"note":"https://github.com/CoBrALab/RABIES/pull/533","project":{"key":"CoBrALab/RABIES","name":"RABIES"}}}
`
	end := regexp.MustCompile(`\{"type":"end","cursor":"\\"50a7\\" [0-9a-f]{16}","poll_after_s":60\}\n$`)
	if !strings.HasPrefix(out, want) || !end.MatchString(out[len(want):]) {
		t.Fatalf("stdout =\n%s\nwant\n%s", out, want)
	}
	if got := strings.Join(*log, "\n"); got != "GET /notifications?per_page=50 auth=Bearer tok inm=" {
		t.Fatalf("requests = %q", got)
	}
}

// items returns the ids of the item messages in out, and its last line.
func items(out string) (ids []string, last string) {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for _, l := range lines {
		var m struct{ Type, ID string }
		json.Unmarshal([]byte(l), &m)
		if m.Type == "item" {
			ids = append(ids, m.ID)
		}
	}
	return ids, lines[len(lines)-1]
}

func TestInboxFollowsPages(t *testing.T) {
	var srv *httptest.Server
	srv, log := fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("page") {
		case "":
			w.Header().Set("ETag", `"first"`)
			w.Header().Set("Link", `<`+srv.URL+`/notifications?per_page=50&page=2>; rel="next", <`+srv.URL+`/notifications?per_page=50&page=2>; rel="last"`)
			w.Write([]byte(`[{"id":"1","subject":{"url":"https://api.github.com/repos/o/r/issues/1"},"repository":{"name":"r","full_name":"o/r"}}]`))
		case "2":
			w.Header().Set("ETag", `"second"`)
			w.Write([]byte(`[{"id":"2","subject":{"url":"https://api.github.com/repos/o/r/issues/2"},"repository":{"name":"r","full_name":"o/r"}}]`))
		}
	})
	code, out, errs := run(t, srv, "inbox")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errs)
	}
	ids, last := items(out)
	if strings.Join(ids, ",") != "1,2" || !strings.HasPrefix(last, `{"type":"end","cursor":"\"first\" `) {
		t.Fatalf("items %v, last line %s; want 1,2 and the first page's ETag", ids, last)
	}
	if len(*log) != 2 {
		t.Fatalf("requests = %q, want 2", *log)
	}
}

func TestInboxNeverSendsTokenOffTheAPI(t *testing.T) {
	var elsewhere []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere = append(elsewhere, r.Header.Get("Authorization"))
		w.Write([]byte("[]"))
	}))
	defer other.Close()
	srv, _ := fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Link", `<`+other.URL+`/notifications?page=2>; rel="next"`)
		w.Write([]byte("[]"))
	})
	run(t, srv, "inbox")
	if len(elsewhere) != 0 {
		t.Fatalf("followed a next link off the API, sending %q", elsewhere)
	}
}

func TestInboxUnchangedSinceCursor(t *testing.T) {
	srv, log := fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"50a7"` {
			w.Header().Set("X-Poll-Interval", "90")
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Write([]byte("[]"))
	})
	writeConfig(t, "owed = []\n") // only notifications, so a 304 is the whole answer
	code, out, errs := run(t, srv, "inbox", "--cursor", `"50a7"`)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errs)
	}
	want := `{"type":"hello","api":1,"plugin":"gh","stream":false}
{"type":"unchanged","poll_after_s":90}
`
	if out != want {
		t.Fatalf("stdout =\n%s\nwant\n%s", out, want)
	}
	if got := (*log)[0]; !strings.HasSuffix(got, `inm="50a7"`) {
		t.Fatalf("request = %q, want If-None-Match \"50a7\"", got)
	}
}

func TestInboxReportsHTTPErrors(t *testing.T) {
	for status, msg := range map[int]string{
		401: "not logged in: run `gh auth login` or set GH_TOKEN (a classic token with the notifications scope)",
		502: "GitHub API: 502 Bad Gateway",
	} {
		srv, _ := fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) })
		code, out, errs := run(t, srv, "inbox")
		_, last := items(out)
		var m struct{ Type, Message string }
		json.Unmarshal([]byte(last), &m)
		if code != 1 || m.Type != "error" || m.Message != msg || strings.TrimSpace(errs) != msg {
			t.Errorf("%d: exit %d, last line %s, stderr %q; want 1, error %q on both", status, code, last, errs, msg)
		}
	}
}

// fakeGH puts a `gh` on PATH that prints token for `gh auth token`.
func fakeGH(t *testing.T, token string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\n[ \"$1 $2\" = \"auth token\" ] && [ -n \"" + token + "\" ] && echo " + token + " && exit 0\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

func TestTokenOrder(t *testing.T) {
	for _, c := range []struct{ ghToken, githubToken, ghCLI, want string }{
		{"a", "b", "c", "Bearer a"},
		{"", "b", "c", "Bearer b"},
		{"", "", "c", "Bearer c"},
	} {
		srv, log := fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("[]")) })
		t.Setenv("GH_TOKEN", c.ghToken)
		t.Setenv("GITHUB_TOKEN", c.githubToken)
		fakeGH(t, c.ghCLI)
		run(t, srv, "inbox")
		if len(*log) != 1 || !strings.Contains((*log)[0], "auth="+c.want+" ") {
			t.Errorf("%+v: requests %q, want auth=%s", c, *log, c.want)
		}
	}
}

func TestNoTokenAnywhere(t *testing.T) {
	srv, log := fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("[]")) })
	t.Setenv("GH_TOKEN", "")
	fakeGH(t, "")
	code, out, _ := run(t, srv, "inbox")
	if _, last := items(out); code != 1 || !strings.Contains(last, `"message":"not logged in`) || len(*log) != 0 {
		t.Fatalf("exit %d, last %s, requests %q; want 1, not logged in, no requests", code, last, *log)
	}
}

func TestInboxUsesConfiguredGroups(t *testing.T) {
	srv, _ := fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("[" + prReview + "]")) })
	dir := filepath.Join(os.Getenv("DKT_CONFIG_DIR"), "plugins", "gh")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "config.toml"), []byte(`
[[group]]
name = "Reviews"
reasons = ["review_requested"]

[[group]]
name = "Everything else"
`), 0o644)
	code, out, errs := run(t, srv, "inbox")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errs)
	}
	lines := strings.Split(out, "\n")
	if lines[1] != `{"type":"groups","groups":[{"id":"reviews","name":"Reviews"},{"id":"everything-else","name":"Everything else"}]}` ||
		!strings.Contains(lines[3], `"group":"reviews"`) {
		t.Fatalf("output =\n%s", out)
	}
}

func TestInboxRejectsBadConfig(t *testing.T) {
	srv, log := fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("[]")) })
	dir := filepath.Join(os.Getenv("DKT_CONFIG_DIR"), "plugins", "gh")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[[group]]\nname = \n"), 0o644)
	code, out, _ := run(t, srv, "inbox")
	if _, last := items(out); code != 1 || !strings.Contains(last, `"type":"error"`) || !strings.Contains(last, "config.toml") || len(*log) != 0 {
		t.Fatalf("exit %d, last %s, requests %d; want an error naming config.toml, before any request", code, last, len(*log))
	}
}

func noContent(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }

func TestActDismissMarksDone(t *testing.T) {
	srv, log := fakeGitHub(t, noContent)
	if code, _, errs := run(t, srv, "act", "27411703286", "d"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errs)
	}
	if got := strings.Join(*log, "\n"); got != "DELETE /notifications/threads/27411703286 auth=Bearer tok inm=" {
		t.Fatalf("requests = %q", got)
	}
}

func TestActUnsubscribeThenMarksDone(t *testing.T) {
	srv, log := fakeGitHub(t, noContent)
	if code, _, errs := run(t, srv, "act", "42", "u"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errs)
	}
	want := "DELETE /notifications/threads/42/subscription auth=Bearer tok inm=\nDELETE /notifications/threads/42 auth=Bearer tok inm="
	if got := strings.Join(*log, "\n"); got != want {
		t.Fatalf("requests =\n%s\nwant\n%s", got, want)
	}
}

func TestActReportsFailure(t *testing.T) {
	srv, log := fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) })
	code, _, errs := run(t, srv, "act", "42", "u")
	if code != 1 || strings.TrimSpace(errs) != "GitHub API: 404 Not Found" {
		t.Fatalf("exit %d, stderr %q; want 1, GitHub API: 404 Not Found", code, errs)
	}
	if len(*log) != 1 {
		t.Fatalf("requests = %q; want only the failed unsubscribe, not mark done", *log)
	}
}

func TestActWithoutTokenSaysHowToLogIn(t *testing.T) {
	srv, log := fakeGitHub(t, noContent)
	t.Setenv("GH_TOKEN", "")
	fakeGH(t, "")
	code, _, errs := run(t, srv, "act", "42", "d")
	if code != 1 || !strings.HasPrefix(errs, "not logged in") || len(*log) != 0 {
		t.Fatalf("exit %d, stderr %q, requests %d; want 1, not logged in, none", code, errs, len(*log))
	}
}

func TestActRejectsBadIDOrVerb(t *testing.T) {
	srv, log := fakeGitHub(t, noContent)
	for _, args := range [][]string{
		{"act", "../../user", "d"}, {"act", "42/subscription", "d"}, {"act", "", "d"}, {"act", "42", "x"}, {"act", "42"},
	} {
		if code, _, _ := run(t, srv, args...); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
	if len(*log) != 0 {
		t.Fatalf("requests = %q, want none", *log)
	}
}

func TestLinkedMarksDone(t *testing.T) {
	srv, log := fakeGitHub(t, noContent)
	if code, _, errs := run(t, srv, "linked", "42", "01M3A3NMCV"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errs)
	}
	if code, _, _ := run(t, srv, "linked", "../x", "01M3A3NMCV"); code != 2 {
		t.Fatalf("linked with a bad id: exit %d, want 2", code)
	}
	if got := strings.Join(*log, "\n"); got != "DELETE /notifications/threads/42 auth=Bearer tok inm=" {
		t.Fatalf("requests = %q", got)
	}
}

func TestVersion(t *testing.T) {
	srv, log := fakeGitHub(t, noContent)
	fakeGH(t, "") // version must not need gh or a token
	if code, out, _ := run(t, srv, "version"); code != 0 || out != "dkt-gh dev\n" {
		t.Fatalf("exit %d, stdout %q; want 0, dkt-gh dev", code, out)
	}
	if len(*log) != 0 {
		t.Fatalf("requests = %q", *log)
	}
}
