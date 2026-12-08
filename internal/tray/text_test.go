package tray

import (
	"bytes"
	"errors"
	"image/png"
	"strings"
	"testing"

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
		v := describe(c.snap, c.err)
		if !strings.Contains(v.status, want) || v.problem != c.problem {
			t.Errorf("%s: got %q problem=%v", want, v.status, v.problem)
		}
	}
	long := &music.State{State: "playing", Track: &music.Track{Name: strings.Repeat("é", 200), Artist: "A"}}
	if got := describe(server.Snapshot{Health: ok, State: long}, nil).playing; len([]rune(got)) > 60 {
		t.Errorf("too long: %d", len([]rune(got)))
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
