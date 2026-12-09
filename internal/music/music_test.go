package music

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fake writes a stand-in osascript, so tests never touch Music. The verb is the
// fourth argument.
func fake(t *testing.T, body string) *Music {
	t.Helper()
	p := filepath.Join(t.TempDir(), "osascript")
	if err := os.WriteFile(p, []byte("#!/bin/sh\ncat >/dev/null\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return New(p)
}

func code(err error) string {
	if err == nil {
		return ""
	}
	return AsError(err).Code
}

const paused = `echo '{"ok":true,"data":{"state":"paused","volume":5}}'`

func TestFailuresAreReported(t *testing.T) {
	for body, want := range map[string]string{
		`echo '{"ok":false,"error_code":"not_running","message":"x"}'`: "not_running",
		`echo 'execution error: Not authorized (-1743)' >&2; exit 1`:   "permission_denied",
		`echo boom >&2; exit 1`: "script_error",
		`echo not-json`:         "script_error",
	} {
		_, err := fake(t, body).Status(context.Background())
		if got := code(err); got != want {
			t.Errorf("%s: got %q want %q", body, got, want)
		}
	}
}

func TestHangIsKilled(t *testing.T) {
	m := fake(t, "sleep 30")
	start := time.Now()
	_, err := m.run(context.Background(), 200*time.Millisecond, "status")
	if code(err) != "timeout" || time.Since(start) > 3*time.Second {
		t.Fatalf("err=%v after %v", err, time.Since(start))
	}
}

func TestUnchangedStateIsNotConfirmed(t *testing.T) {
	_, err := fake(t, paused).Do(context.Background(), Command{Name: "play"})
	if got := code(err); got != "not_confirmed" {
		t.Fatalf("got %q", got)
	}
}

func TestBadCommandsNeverRunAScript(t *testing.T) {
	m := fake(t, "echo ran >&2; exit 1")
	for _, c := range []Command{
		{Name: "quit"},
		{Name: "volume", Args: map[string]any{"level": 101.0}},
		{Name: "seek"},
		{Name: "play_track", Args: map[string]any{"id": `"; do shell script "x`}},
	} {
		_, err := m.Do(context.Background(), c)
		if got := code(err); got != "bad_args" && got != "bad_command" {
			t.Errorf("%+v: got %q", c, got)
		}
	}
}

func TestCommandCancelsLibraryRead(t *testing.T) {
	m := fake(t, `if [ "$4" = search ]; then sleep 20; fi; `+paused)
	library := make(chan error, 1)
	go func() {
		_, err := m.Library(context.Background(), "search", "x")
		library <- err
	}()
	time.Sleep(300 * time.Millisecond)
	start := time.Now()
	if _, err := m.Do(context.Background(), Command{Name: "pause"}); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 3*time.Second {
		t.Errorf("command waited %v", time.Since(start))
	}
	if got := code(<-library); got != "canceled" {
		t.Errorf("library got %q", got)
	}
}

func TestPollSkipsWhenBusy(t *testing.T) {
	m := fake(t, paused)
	m.slot <- struct{}{}
	if _, ran, err := m.Poll(context.Background()); ran || err != nil {
		t.Fatalf("ran=%v err=%v", ran, err)
	}
	m.release()
	if s, ran, err := m.Poll(context.Background()); !ran || err != nil || s.State != "paused" {
		t.Fatalf("ran=%v err=%v", ran, err)
	}
}
