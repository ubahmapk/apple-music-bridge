package tray

import (
	"bytes"
	"errors"
	"image/png"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/ubahmapk/apple-music-bridge/internal/config"
	"github.com/ubahmapk/apple-music-bridge/internal/music"
	"github.com/ubahmapk/apple-music-bridge/internal/server"
)

func TestDescribe(t *testing.T) {
	ok := server.Health{OK: true, Control: true}
	broken := server.Health{Control: true, Error: &music.Error{Code: "not_running", Message: "Music is not running"}}
	for want, c := range map[string]struct {
		snap    server.Snapshot
		err     error
		problem bool
	}{
		"nothing connected": {snap: server.Snapshot{Health: ok}},
		"1 connected":       {snap: server.Snapshot{Health: ok, Streams: 1}},
		"control is off":    {snap: server.Snapshot{Health: server.Health{OK: true}}},
		"not running":       {snap: server.Snapshot{Health: broken}, problem: true},
		"Settings file":     {snap: server.Snapshot{Health: ok}, err: errors.New("bad"), problem: true},
	} {
		v := describe(c.snap, c.err, "")
		if !strings.Contains(v.status, want) || v.problem != c.problem {
			t.Errorf("%s: got %q problem=%v", want, v.status, v.problem)
		}
	}
	long := &music.State{State: "playing", Track: &music.Track{Name: strings.Repeat("é", 200), Artist: "A"}}
	if got := describe(server.Snapshot{Health: ok, State: long}, nil, "").playing; len([]rune(got)) > 60 {
		t.Errorf("too long: %d", len([]rune(got)))
	}
	// A saved address that cannot be used outranks a healthy Music, but not a bad settings file.
	v := describe(server.Snapshot{Health: ok}, nil, "cannot listen on 192.0.2.5:8765")
	if !v.problem || !strings.Contains(v.status, "cannot listen on 192.0.2.5") {
		t.Errorf("listen problem not shown: %q", v.status)
	}
	if v := describe(server.Snapshot{Health: ok}, errors.New("bad"), "x"); !strings.Contains(v.status, "Settings file") {
		t.Errorf("settings error should come first: %q", v.status)
	}
}

func TestChoicesAndListeningLine(t *testing.T) {
	got := choices([]config.Iface{{Name: "en0", Addr: netip.MustParseAddr("192.0.2.5")}}, "8765")
	want := []choice{
		{"This Mac only (127.0.0.1)", "127.0.0.1:8765"},
		{"192.0.2.5 (en0)", "192.0.2.5:8765"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
	// With no network address the list still offers this Mac only.
	if got := choices(nil, "8765"); len(got) != 1 || got[0].addr != "127.0.0.1:8765" {
		t.Errorf("got %v", got)
	}
	if got := listeningLine("127.0.0.1:8765", "127.0.0.1:8765"); got != "Listening on: 127.0.0.1:8765" {
		t.Errorf("got %q", got)
	}
	if got := listeningLine("127.0.0.1:8765", "192.0.2.5:8765"); !strings.Contains(got, "(saved: 192.0.2.5:8765)") {
		t.Errorf("got %q", got)
	}
}

func TestIconsAreDistinctPNGs(t *testing.T) {
	normal, problem := icon(false), icon(true)
	for _, b := range [][]byte{normal, problem} {
		if _, err := png.Decode(bytes.NewReader(b)); err != nil {
			t.Fatal(err)
		}
	}
	if bytes.Equal(normal, problem) {
		t.Error("icons look the same")
	}
}
