package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ubahmapk/apple-music-bridge/internal/config"
	"github.com/ubahmapk/apple-music-bridge/internal/music"
)

// setup returns a server whose fake osascript records every run.
func setup(t *testing.T) (*Server, *config.Store, func() int) {
	t.Helper()
	dir := t.TempDir()
	bin, runs := filepath.Join(dir, "osascript"), filepath.Join(dir, "runs")
	body := "#!/bin/sh\ncat >/dev/null\necho x >>'" + runs + "'\n" + `echo '{"ok":true,"data":{"state":"paused","volume":5}}'` + "\n"
	if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := config.Open(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(Options{Music: music.New(bin), Store: store, Listen: "127.0.0.1:8765", Version: "test", Heartbeat: 50 * time.Millisecond})
	return s, store, func() int {
		b, _ := os.ReadFile(runs)
		return strings.Count(string(b), "x")
	}
}

type req struct {
	method, path, body, remote, host string
	headers                          map[string]string
}

func good() req {
	return req{
		method: "POST", path: "/v1/command", body: `{"name":"pause"}`,
		remote: "127.0.0.1:50000", host: "127.0.0.1:8765",
		headers: map[string]string{Header: "1", "Content-Type": "application/json"},
	}
}

func send(s *Server, q req) (int, result) {
	r := httptest.NewRequestWithContext(context.Background(), q.method, q.path, strings.NewReader(q.body))
	r.RemoteAddr, r.Host = q.remote, q.host
	for k, v := range q.headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	var res result
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	return w.Code, res
}

func TestRefusedRequestsRunNoScript(t *testing.T) {
	s, _, runs := setup(t)
	cases := map[string]func(*req){
		"stranger":        func(q *req) { q.remote = "192.0.2.50:1234" },
		"stranger mapped": func(q *req) { q.remote = "[::ffff:192.0.2.50]:1234" },
		"forwarded for": func(q *req) {
			q.remote = "192.0.2.50:1234"
			q.headers["X-Forwarded-For"] = "127.0.0.1"
		},
		"browser origin": func(q *req) { q.headers["Origin"] = "http://example.com" },
		"preflight":      func(q *req) { q.method = "OPTIONS" },
		"no header":      func(q *req) { delete(q.headers, Header) },
		"web page GET": func(q *req) {
			q.method, q.path, q.headers = "GET", "/v1/search?q=x", map[string]string{}
		},
		"rebound name":  func(q *req) { q.host = "evil.example:8765" },
		"foreign ip":    func(q *req) { q.host = "192.0.2.1:8765" },
		"wrong port":    func(q *req) { q.host = "127.0.0.1:80" },
		"form post":     func(q *req) { q.headers["Content-Type"] = "text/plain" },
		"state removed": func(q *req) { q.method, q.path = "GET", "/v1/state" },
	}
	for name, change := range cases {
		q := good()
		change(&q)
		if status, _ := send(s, q); status < 400 {
			t.Errorf("%s: status %d", name, status)
		}
	}
	if n := runs(); n != 0 {
		t.Errorf("%d scripts ran", n)
	}
	if got := s.Snapshot().LastRefused; got != "192.0.2.50" {
		t.Errorf("last refused %q", got)
	}
}

func TestAllowedAddressAndHosts(t *testing.T) {
	s, store, _ := setup(t)
	q := good()
	q.remote = "192.0.2.10:4000"
	if status, res := send(s, q); status != 403 || res.Code != "address_not_allowed" || res.Message != "192.0.2.10" {
		t.Fatalf("before allow: %d %+v", status, res.Error)
	}
	if err := store.Update(func(c *config.Config) { c.Allow = []string{"192.0.2.10"} }); err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"127.0.0.1:8765", "localhost:8765", "[::1]:8765"} {
		q.host = host
		if status, res := send(s, q); status != 200 || !res.OK {
			t.Errorf("%s: %d %+v", host, status, res.Error)
		}
	}
}

func TestControlSwitchedOff(t *testing.T) {
	s, store, runs := setup(t)
	if err := store.Update(func(c *config.Config) { c.AllowControl = false }); err != nil {
		t.Fatal(err)
	}
	status, res := send(s, good())
	if status != 200 || res.OK || res.Code != "control_disabled" || runs() != 0 {
		t.Fatalf("status %d res %+v runs %d", status, res.Error, runs())
	}
	if s.Snapshot().Health.Control {
		t.Error("health still says control is on")
	}
}

func TestNewStreamReplacesOldOne(t *testing.T) {
	s, _, _ := setup(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	s.listen = strings.TrimPrefix(srv.URL, "http://")

	open := func() (*http.Response, *bufio.Reader) {
		r, _ := http.NewRequestWithContext(context.Background(), "GET", srv.URL+"/v1/events", nil)
		r.Header.Set(Header, "1")
		res, err := http.DefaultClient.Do(r)
		if err != nil || res.StatusCode != 200 {
			t.Fatal(res, err)
		}
		br := bufio.NewReader(res.Body)
		if line, err := br.ReadString('\n'); err != nil || line != "event: health\n" {
			t.Fatalf("%q %v", line, err)
		}
		return res, br
	}
	first, firstReader := open()
	defer func() { _ = first.Body.Close() }()
	second, _ := open()
	defer func() { _ = second.Body.Close() }()

	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for {
			if _, err := firstReader.ReadString('\n'); err != nil {
				return
			}
		}
	}()
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		t.Fatal("old stream still open")
	}
	if n := s.Snapshot().Streams; n != 1 {
		t.Errorf("%d streams", n)
	}
}

func TestChanged(t *testing.T) {
	a := &music.State{State: "playing", Position: 10}
	if changed(a, &music.State{State: "playing", Position: 12}, 2*time.Second) {
		t.Error("normal progress reported as a change")
	}
	if !changed(a, &music.State{State: "playing", Position: 60}, 2*time.Second) {
		t.Error("seek not noticed")
	}
	if !changed(a, &music.State{State: "paused", Position: 12}, 2*time.Second) {
		t.Error("pause not noticed")
	}
}
