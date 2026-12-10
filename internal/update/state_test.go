package update

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMarker(t *testing.T) {
	m := filepath.Join(t.TempDir(), "marker")
	if got := ReadMarker(m, "n"); got != (Marker{}) {
		t.Errorf("a missing marker read as %+v", got)
	}
	if err := MarkStarted(m, "n"); err != nil {
		t.Fatal(err)
	}
	if got := ReadMarker(m, "n"); got.PID != os.Getpid() || got.Healthy || got.Failed {
		t.Errorf("started = %+v", got)
	}
	if got := ReadMarker(m, "other"); got != (Marker{}) {
		t.Errorf("another attempt's marker counted: %+v", got)
	}
	if err := MarkHealthy(m, "n"); err != nil {
		t.Fatal(err)
	}
	if got := ReadMarker(m, "n"); !got.Healthy {
		t.Errorf("healthy = %+v", got)
	}
	if err := MarkFailed(m, "n"); err != nil {
		t.Fatal(err)
	}
	if got := ReadMarker(m, "n"); !got.Failed || got.Healthy {
		t.Errorf("failed = %+v", got)
	}
	if err := os.WriteFile(m, []byte("healthy\nnonsense\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ReadMarker(m, "n"); got != (Marker{}) {
		t.Errorf("a garbled marker read as %+v", got)
	}
}

func TestMarkingDoesNothingOnAnOrdinaryStart(t *testing.T) {
	if err := MarkStarted("", "n"); err != nil {
		t.Error(err)
	}
	if err := MarkHealthy("", "n"); err != nil {
		t.Error(err)
	}
}

func TestOutcomeIsReadOnce(t *testing.T) {
	p := filepath.Join(t.TempDir(), "outcome.json")
	if _, ok := ReadOutcome(p); ok {
		t.Error("an outcome came from nowhere")
	}
	want := Outcome{At: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC), From: "0.2.0", To: "0.3.0", Result: "rolled_back", Reason: "it did not start"}
	if err := WriteOutcome(p, want); err != nil {
		t.Fatal(err)
	}
	got, ok := ReadOutcome(p)
	if !ok || !got.At.Equal(want.At) || got.Result != want.Result || got.Reason != want.Reason {
		t.Errorf("got %+v %v", got, ok)
	}
	if _, ok := ReadOutcome(p); ok {
		t.Error("the outcome was shown twice")
	}
}

func TestNonce(t *testing.T) {
	a, err := NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewNonce()
	if len(a) != 32 || a == b {
		t.Errorf("nonces %q %q", a, b)
	}
}

func TestPathsAreNextToTheSettings(t *testing.T) {
	p := PathsFor("/x/y/config.toml")
	if p.Marker != "/x/y/update-marker" || p.Outcome != "/x/y/update-result.json" {
		t.Errorf("%+v", p)
	}
}

func TestInStageAndClear(t *testing.T) {
	app := appDir(t, t.TempDir(), "x")
	if InStage(app) {
		t.Error("the installed app counted as a staged copy")
	}
	if !InStage(filepath.Join(StageDir(app), "new", AppName)) {
		t.Error("a staged copy was not recognised")
	}
	if err := Clear(app); err != nil {
		t.Errorf("clearing nothing: %v", err)
	}
	// A staging folder with no PENDING file is not ours to delete.
	if err := os.Mkdir(StageDir(app), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Clear(app); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(StageDir(app)); err != nil {
		t.Error("Clear removed a folder with no unfinished update in it")
	}
	if err := os.WriteFile(filepath.Join(StageDir(app), pendingFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Clear(app); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(StageDir(app)); err == nil {
		t.Error("the unfinished update was not cleared")
	}
}

func TestLeftover(t *testing.T) {
	app := appDir(t, t.TempDir(), "x")
	if _, ok := Leftover(app); ok {
		t.Error("a leftover from nothing")
	}
	if err := os.Mkdir(StageDir(app), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, ok := Leftover(app); ok {
		t.Error("a staging folder with no pending update counted")
	}
	if err := os.WriteFile(filepath.Join(StageDir(app), pendingFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := Leftover(app); !ok {
		t.Error("an unfinished update was not noticed")
	}
}
