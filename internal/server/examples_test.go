package server

import (
	"context"
	"encoding/json"
	"flag"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ubahmapk/apple-music-bridge/internal/config"
	"github.com/ubahmapk/apple-music-bridge/internal/music"
	"github.com/ubahmapk/apple-music-bridge/internal/update"
)

// api/examples holds one real message of each kind, for client authors to test
// against. Run with -update after changing the wire format.
var rewrite = flag.Bool("update", false, "rewrite api/examples")

const examples = "../../api/examples"

// fakeLibrary answers like Music would, with invented data.
const fakeLibrary = `#!/bin/sh
cat >/dev/null
state='{"state":"paused","volume":40,"position":12.5,"track":{"id":"00000000000000A1","name":"Example Song","artist":"Example Artist","album":"Example Album","duration":201.5},"playlist":{"id":"00000000000000B1","name":"Example Playlist"},"shuffle":false,"shuffle_mode":"songs","repeat":"off"}'
case "$4" in
playlists) echo '{"ok":true,"data":[{"id":"00000000000000B1","name":"Example Playlist"},{"id":"00000000000000B2","name":"Another Playlist"}]}' ;;
tracks) echo '{"ok":true,"data":[{"id":"00000000000000A1","name":"Example Song","artist":"Example Artist","album":"Example Album"},{"id":"00000000000000A2","name":"Another Song","artist":"Example Artist","album":"Example Album"}]}' ;;
search) echo '{"ok":true,"data":[{"id":"00000000000000A1","name":"Example Song","artist":"Example Artist","album":"Example Album"}]}' ;;
play_track) echo '{"ok":false,"error_code":"not_found","message":"no track with that id"}' ;;
*) echo "{\"ok\":true,\"data\":$state}" ;;
esac
`

func checkExample(t *testing.T, name string, got []byte) {
	t.Helper()
	var value any
	if err := json.Unmarshal(got, &value); err != nil {
		t.Fatalf("%s: %v: %s", name, err, got)
	}
	path := filepath.Join(examples, name+".json")
	if *rewrite {
		pretty, _ := json.MarshalIndent(value, "", "  ")
		if err := os.MkdirAll(examples, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(pretty, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var want any
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if !reflect.DeepEqual(value, want) {
		t.Errorf("%s no longer matches the bridge.\ngot:  %s", path, got)
	}
}

func TestExampleMessages(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "osascript")
	if err := os.WriteFile(bin, []byte(fakeLibrary), 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := config.Open(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	player := music.New(bin)
	s := New(Options{Music: player, Store: store, Listen: "127.0.0.1:8765", Version: "example"})

	reply := func(name, method, path, body string, change func(*req)) {
		q := good()
		q.method, q.path, q.body = method, path, body
		if change != nil {
			change(&q)
		}
		r := httptest.NewRequestWithContext(context.Background(), q.method, q.path, strings.NewReader(q.body))
		r.RemoteAddr, r.Host = q.remote, q.host
		for k, v := range q.headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		checkExample(t, name, w.Body.Bytes())
	}
	// events checks what a newly connected stream is sent first.
	events := func(prefix string) {
		_, first := s.subscribe(netip.MustParseAddr("127.0.0.1"))
		for _, e := range first {
			b, _ := json.Marshal(e.data)
			checkExample(t, prefix+"-"+e.name, b)
		}
	}

	events("event-starting")

	st, err := player.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s.observe(st, nil)
	events("event-ok")

	s.observe(nil, &music.Error{Code: "not_running", Message: "Music is not running"})
	events("event-music-closed")

	s.ReportUpdate(update.Status{Stage: "updated", Version: "0.3.0"})
	_, after := s.subscribe(netip.MustParseAddr("127.0.0.1"))
	last, err := json.Marshal(after[len(after)-1].data)
	if err != nil {
		t.Fatal(err)
	}
	checkExample(t, "event-update", last)

	if err := store.Update(func(c *config.Config) { c.AllowRemoteUpdate = true }); err != nil {
		t.Fatal(err)
	}
	s.SetUpdater(func() (string, error) { return "0.3.0", nil })
	reply("command-update", "POST", "/v1/command", `{"id":"4","name":"update"}`, nil)
	reply("info", "GET", "/v1/info", "", nil)
	reply("playlists", "GET", "/v1/playlists", "", nil)
	reply("tracks", "GET", "/v1/tracks", "", nil)
	reply("search", "GET", "/v1/search?q=example", "", nil)
	checkExample(t, "command-request", []byte(`{"id":"4","name":"play_playlist","args":{"id":"00000000000000B1"}}`))
	reply("command-ok", "POST", "/v1/command", `{"id":"1","name":"pause"}`, nil)
	checkExample(t, "command-request-fade-out", []byte(`{"id":"7","name":"fade_out","args":{"seconds":5}}`))
	reply("command-not-playing", "POST", "/v1/command", `{"id":"7","name":"fade_out","args":{"seconds":5}}`, nil)
	checkExample(t, "command-request-crossfade", []byte(`{"id":"8","name":"crossfade","args":{"seconds":6}}`))
	checkExample(t, "command-request-crossfade-playlist", []byte(`{"id":"9","name":"crossfade","args":{"seconds":6,"playlist":"00000000000000B2"}}`))
	checkExample(t, "command-request-urgent", []byte(`{"id":"5","name":"mute","urgent":true}`))
	reply("command-failed", "POST", "/v1/command", `{"id":"2","name":"play_track","args":{"id":"00000000000000FF"}}`, nil)
	reply("refused-address", "GET", "/v1/info", "", func(q *req) { q.remote = "192.0.2.50:1234" })
	reply("refused-host", "GET", "/v1/info", "", func(q *req) { q.host = "mac.example.com:8765" })

	// A busy bridge answers "queued" and sends the result as an event. The
	// running command is a stand-in, and no worker starts, so nothing runs.
	tap, _ := s.subscribe(netip.MustParseAddr("127.0.0.1"))
	s.q.mu.Lock()
	s.q.running, s.q.worker = &entry{}, true
	s.q.mu.Unlock()
	reply("command-queued", "POST", "/v1/command", `{"id":"6","name":"volume","args":{"level":30}}`, nil)
	eventOf := func(name string) []byte {
		for len(tap.events) > 0 {
			if e := <-tap.events; e.name == name {
				b, _ := json.Marshal(e.data)
				return b
			}
		}
		t.Fatalf("no %s event", name)
		return nil
	}
	checkExample(t, "event-queue", eventOf("queue"))
	s.dropWaiting(&music.Error{Code: "canceled", Message: "dropped by queue_clear"})
	checkExample(t, "event-command-result", eventOf("command_result"))
	s.Close()

	if err := store.Update(func(c *config.Config) { c.AllowControl = false }); err != nil {
		t.Fatal(err)
	}
	reply("command-control-disabled", "POST", "/v1/command", `{"id":"3","name":"play"}`, nil)
}
