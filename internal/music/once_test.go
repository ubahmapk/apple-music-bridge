package music

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const onceID = "00000000000000A1"

func TestPlayTrackOnceArguments(t *testing.T) {
	run := func(args map[string]any) ([]string, error) {
		return scriptArgs(Command{Name: "play_track", Args: args})
	}
	if got, err := run(map[string]any{"id": onceID}); err != nil || len(got) != 2 {
		t.Errorf("plain: %v %v", got, err)
	}
	if got, err := run(map[string]any{"id": onceID, "once": false}); err != nil || len(got) != 2 {
		t.Errorf("once false: %v %v", got, err)
	}
	if got, err := run(map[string]any{"id": onceID, "once": true}); err != nil || len(got) != 3 || got[2] != "once" {
		t.Errorf("once true: %v %v", got, err)
	}
	for _, bad := range []any{"true", 1.0, nil} {
		if _, err := run(map[string]any{"id": onceID, "once": bad}); code(err) != "bad_args" {
			t.Errorf("once=%v accepted", bad)
		}
	}
	if _, err := scriptArgs(Command{Name: "play_playlist", Args: map[string]any{"id": onceID, "once": true}}); code(err) != "bad_args" {
		t.Error("once accepted for a playlist")
	}
}

// The script gets "once" as its third argument, and only when asked for.
func TestPlayTrackOnceReachesTheScript(t *testing.T) {
	m := fake(t, `[ "$4" = status ] || echo "$@" >"$(dirname "$0")/args"; `+paused)
	argsFile := filepath.Join(filepath.Dir(m.bin), "args")
	lastArgs := func() string {
		b, _ := os.ReadFile(argsFile)
		return strings.TrimSpace(string(b))
	}
	_, _ = m.Do(context.Background(), Command{Name: "play_track", Args: map[string]any{"id": onceID, "once": true}})
	if got := lastArgs(); !strings.HasSuffix(got, "play_track "+onceID+" once") {
		t.Errorf("with once, script got %q", got)
	}
	_, _ = m.Do(context.Background(), Command{Name: "play_track", Args: map[string]any{"id": onceID}})
	if got := lastArgs(); !strings.HasSuffix(got, "play_track "+onceID) {
		t.Errorf("without once, script got %q", got)
	}
}
