package main

import (
	"testing"

	"github.com/ubahmapk/apple-music-bridge/internal/update"
)

// The old bridge builds the helper's command line in package update, and the
// subcommand parses it here. They must agree on every flag, or an update would
// swap the app and then fail to start the helper.
func TestWatchdogFlagsMatchWhatTheBridgeSends(t *testing.T) {
	path := "/x/config.toml"
	w := &update.Watchdog{
		App: "/Apps/A.app", Previous: "/Apps/.s/new/A.app", StageDir: "/Apps/.s", Marker: "/x/m",
		Nonce: "n", Outcome: "/x/o.json", Config: path, From: "0.2.0", To: "0.3.0", WaitPID: 42,
	}
	args := update.WatchdogArgs(w)
	if args[0] != "update-watchdog" {
		t.Fatalf("first argument = %q", args[0])
	}
	cmd, _, err := rootCommand("/default").Find(args)
	if err != nil || cmd.Name() != "update-watchdog" {
		t.Fatalf("the subcommand was not found: %v", err)
	}
	if err := cmd.ParseFlags(args[1:]); err != nil {
		t.Fatalf("the subcommand rejects the arguments the bridge builds: %v", err)
	}
	for flag, want := range map[string]string{
		"app": w.App, "previous": w.Previous, "stage": w.StageDir, "marker": w.Marker, "nonce": "n",
		"outcome": w.Outcome, "from": "0.2.0", "to": "0.3.0", "wait-pid": "42",
	} {
		if got := cmd.Flags().Lookup(flag).Value.String(); got != want {
			t.Errorf("--%s = %q, want %q", flag, got, want)
		}
	}
}
