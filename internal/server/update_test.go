package server

import (
	"net/netip"
	"testing"

	"github.com/ubahmapk/apple-music-bridge/internal/config"
	"github.com/ubahmapk/apple-music-bridge/internal/update"
)

func allowUpdates(t *testing.T, store *config.Store) {
	t.Helper()
	if err := store.Update(func(c *config.Config) { c.AllowRemoteUpdate = true }); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateCommand(t *testing.T) {
	for name, tc := range map[string]struct {
		allow, control bool
		body, want     string
		starts         int
	}{
		"off by default":      {false, true, `{"name":"update"}`, "update_disabled", 0},
		"control off":         {true, false, `{"name":"update"}`, "control_disabled", 0},
		"caller picks a file": {true, true, `{"name":"update","args":{"version":"9.9.9"}}`, "bad_args", 0},
		"allowed":             {true, true, `{"name":"update"}`, "", 1},
	} {
		t.Run(name, func(t *testing.T) {
			s, store, runs := setup(t)
			if tc.allow {
				allowUpdates(t, store)
			}
			if err := store.Update(func(c *config.Config) { c.AllowControl = tc.control }); err != nil {
				t.Fatal(err)
			}
			starts := 0
			s.SetUpdater(func() (string, error) { starts++; return "0.3.0", nil })
			q := good()
			q.body = tc.body
			_, res := send(s, q)
			code := ""
			if res.Error != nil {
				code = res.Code
			}
			if code != tc.want || starts != tc.starts || res.OK != (tc.want == "") || runs() != 0 {
				t.Errorf("code %q starts %d ok %v runs %d", code, starts, res.OK, runs())
			}
		})
	}
}

func TestUpdateRefusalReachesTheCaller(t *testing.T) {
	s, store, _ := setup(t)
	allowUpdates(t, store)
	q := good()
	q.body = `{"name":"update"}`
	if _, res := send(s, q); res.Error == nil || res.Code != "update_unavailable" {
		t.Errorf("with no updater: %+v", res.Error)
	}
	s.SetUpdater(func() (string, error) { return "", &update.Refusal{Code: "up_to_date", Message: "m"} })
	if _, res := send(s, q); res.Error == nil || res.Code != "up_to_date" {
		t.Errorf("refusal: %+v", res.Error)
	}
}

// A stream that connects after the restart still learns how the update went.
func TestNewStreamGetsTheLastUpdate(t *testing.T) {
	s, _, _ := setup(t)
	peer := netip.MustParseAddr("127.0.0.1")
	if _, first := s.subscribe(peer); len(first) != 2 {
		t.Fatalf("an update is reported when there was none: %v", first)
	}
	s.ReportUpdate(update.Status{Stage: "updated", Version: "0.3.0"})
	_, first := s.subscribe(peer)
	if len(first) != 3 || first[2].name != "update" {
		t.Fatalf("got %v", first)
	}
}

// An update asked for while a command runs is dropped, and commands are turned
// away while an update restarts the bridge.
func TestUpdateAndCommandsDoNotOverlap(t *testing.T) {
	s, store, runs := setup(t)
	allowUpdates(t, store)
	starts := 0
	s.SetUpdater(func() (string, error) { starts++; return "0.3.0", nil })
	ask := good()
	ask.body = `{"name":"update"}`

	s.running.Add(1) // a command in progress
	if _, res := send(s, ask); res.Error == nil || res.Code != "busy" || starts != 0 {
		t.Errorf("during a command: %+v, %d starts", res.Error, starts)
	}
	s.running.Add(-1)
	if _, res := send(s, ask); !res.OK || starts != 1 {
		t.Errorf("afterwards: %+v, %d starts", res.Error, starts)
	}

	release := s.HoldCommands()
	if _, res := send(s, good()); res.Error == nil || res.Code != "busy" || runs() != 0 {
		t.Errorf("command during the restart: %+v, %d runs", res.Error, runs())
	}
	release()
	if _, res := send(s, good()); !res.OK {
		t.Errorf("command after a failed update: %+v", res.Error)
	}
}
