package update

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func serve(t *testing.T, status int, body string) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "apple-music-bridge" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("request carries more than the generic client name: %v", r.Header)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return s.URL
}

func TestCheck(t *testing.T) {
	release := func(tag string) string {
		return `{"tag_name":"` + tag + `","html_url":"` + Page + `/tag/` + tag + `"}`
	}
	cases := []struct {
		name, current string
		status        int
		body          string
		check         func(Result) bool
		message       string
	}{
		{"none yet", "8940fa1", 404, `{}`, func(r Result) bool { return r.None && !r.Offer() }, "No release"},
		{"newer", "v0.1.0", 200, release("v0.2.0"), func(r Result) bool { return r.Newer && r.Offer() }, "newer version"},
		{"same", "v0.2.0", 200, release("v0.2.0"), func(r Result) bool { return !r.Newer && !r.Unknown && !r.Offer() }, "up to date"},
		{"ahead of the release", "v0.2.0-3-gabc123", 200, release("v0.2.0"), func(r Result) bool { return !r.Newer && !r.Offer() }, "up to date"},
		{"older tag than this build", "v1.0.0", 200, release("v0.9.0"), func(r Result) bool { return !r.Newer }, "up to date"},
		{"a plain build", "8940fa1", 200, release("v0.2.0"), func(r Result) bool { return r.Unknown && r.Offer() }, "not a release build"},
		{"dev", "dev", 200, release("v0.2.0"), func(r Result) bool { return r.Unknown }, "not a release build"},
	}
	for _, c := range cases {
		r, err := Check(t.Context(), http.DefaultClient, serve(t, c.status, c.body), c.current)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !c.check(r) || !strings.Contains(r.Message(), c.message) {
			t.Errorf("%s: %+v, message %q", c.name, r, r.Message())
		}
	}
}

func TestCheckErrors(t *testing.T) {
	if _, err := Check(t.Context(), http.DefaultClient, serve(t, 500, ``), "v0.1.0"); err == nil {
		t.Error("a server error was accepted")
	}
	if _, err := Check(t.Context(), http.DefaultClient, serve(t, 200, `not json`), "v0.1.0"); err == nil {
		t.Error("an unreadable answer was accepted")
	}
	if _, err := Check(t.Context(), http.DefaultClient, serve(t, 200, `{"tag_name":""}`), "v0.1.0"); err == nil {
		t.Error("an answer with no tag was accepted")
	}
	if _, err := Check(t.Context(), http.DefaultClient, "http://127.0.0.1:1/", "v0.1.0"); err == nil {
		t.Error("an unreachable server was accepted")
	}
}

// The page that is opened never comes from the answer unless it is under the project's releases.
func TestCheckNeverOpensAnotherAddress(t *testing.T) {
	r, err := Check(t.Context(), http.DefaultClient, serve(t, 200, `{"tag_name":"v9.0.0","html_url":"https://evil.example/x"}`), "v0.1.0")
	if err != nil || r.URL != Page {
		t.Errorf("got %q, %v", r.URL, err)
	}
}

func TestParse(t *testing.T) {
	for in, want := range map[string][3]int{"v1.2.3": {1, 2, 3}, "1.2.3": {1, 2, 3}, "v0.2.0-3-gabc": {0, 2, 0}} {
		if got, ok := parse(in); !ok || got != want {
			t.Errorf("%s: %v %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "dev", "8940fa1", "8940fa1-dirty"} {
		if _, ok := parse(in); ok {
			t.Errorf("%q parsed as a version", in)
		}
	}
}
