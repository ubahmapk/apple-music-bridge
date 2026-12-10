package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// harness stands in for the folders, processes and the new app of an update.
type harness struct {
	t     *testing.T
	w     *Watchdog
	app   string // path of the installed app; holds the new app after the swap
	stage string

	mu       sync.Mutex
	launches [][]string
	stopped  []int
	dead     map[int]bool
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	parent := t.TempDir()
	app := appDir(t, parent, "old")
	h := &harness{t: t, app: app, dead: map[int]bool{}}

	// The state right after Swap: the app's path holds the new app, and the old
	// one waits in the staging folder.
	h.stage = StageDir(app)
	prev := filepath.Join(h.stage, "new", AppName)
	if err := os.MkdirAll(filepath.Dir(prev), 0o700); err != nil {
		t.Fatal(err)
	}
	newApp := appDir(t, t.TempDir(), "new")
	if err := os.Rename(app, prev); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(newApp, app); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.stage, pendingFile), []byte("0.3.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	h.w = &Watchdog{
		App: app, Previous: prev, StageDir: h.stage,
		Marker: filepath.Join(dir, "marker"), Nonce: "n1", Outcome: filepath.Join(dir, "outcome.json"),
		From: "0.2.0", To: "0.3.0", WaitPID: 100,
		WaitExit: 200 * time.Millisecond, Timeout: 300 * time.Millisecond, Poll: 5 * time.Millisecond,
		Exchange: Exchange,
		Launch: func(_ context.Context, app string, args ...string) error {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.launches = append(h.launches, append([]string{app}, args...))
			return nil
		},
		Alive: func(pid int) bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			return !h.dead[pid]
		},
		Stop: func(pid int) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.stopped = append(h.stopped, pid)
			h.dead[pid] = true
		},
	}
	h.dead[100] = true // the old bridge has already quit
	return h
}

func (h *harness) launched() [][]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([][]string(nil), h.launches...)
}

func (h *harness) outcome() Outcome {
	h.t.Helper()
	o, ok := ReadOutcome(h.w.Outcome)
	if !ok {
		h.t.Fatal("no outcome was recorded")
	}
	return o
}

func (h *harness) expectOld() {
	h.t.Helper()
	if who(h.t, h.app) != "old" {
		h.t.Errorf("the app's path holds %q, want the old app", who(h.t, h.app))
	}
	if _, err := os.Stat(h.stage); err == nil {
		h.t.Error("the staging folder was left behind")
	}
}

func TestWatchdogSuccess(t *testing.T) {
	h := newHarness(t)
	go func() {
		time.Sleep(20 * time.Millisecond)
		_ = MarkStarted(h.w.Marker, "n1")
		time.Sleep(20 * time.Millisecond)
		_ = MarkHealthy(h.w.Marker, "n1")
	}()
	if err := h.w.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if who(t, h.app) != "new" {
		t.Errorf("the app's path holds %q", who(t, h.app))
	}
	if _, err := os.Stat(h.stage); err == nil {
		t.Error("the old version was kept after a good update")
	}
	if o := h.outcome(); o.Result != "updated" || o.From != "0.2.0" || o.To != "0.3.0" {
		t.Errorf("outcome = %+v", o)
	}
	l := h.launched()
	if len(l) != 1 || l[0][0] != h.app || l[0][1] != "--args" || l[0][2] != "--update-marker" || l[0][5] != "n1" {
		t.Errorf("launches = %v", l)
	}
}

func TestWatchdogRollsBackWhenTheNewBridgeNeverReports(t *testing.T) {
	h := newHarness(t)
	if err := h.w.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.expectOld()
	if o := h.outcome(); o.Result != "rolled_back" || o.Reason == "" {
		t.Errorf("outcome = %+v", o)
	}
	// It was started once, then the old one was started again.
	if l := h.launched(); len(l) != 2 || len(l[1]) != 1 || l[1][0] != h.app {
		t.Errorf("launches = %v", l)
	}
}

func TestWatchdogRollsBackWhenTheNewBridgeSaysItFailed(t *testing.T) {
	h := newHarness(t)
	go func() {
		time.Sleep(20 * time.Millisecond)
		_ = MarkFailed(h.w.Marker, "n1")
	}()
	start := time.Now()
	if err := h.w.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > h.w.Timeout {
		t.Error("it waited out the whole time instead of acting on the failure")
	}
	h.expectOld()
	if h.outcome().Result != "rolled_back" {
		t.Error("not rolled back")
	}
}

func TestWatchdogRollsBackWhenTheNewBridgeDies(t *testing.T) {
	h := newHarness(t)
	go func() {
		time.Sleep(20 * time.Millisecond)
		_ = MarkStarted(h.w.Marker, "n1")
		pid := os.Getpid()
		time.Sleep(20 * time.Millisecond)
		h.mu.Lock()
		h.dead[pid] = true
		h.mu.Unlock()
	}()
	if err := h.w.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.expectOld()
	if len(h.stopped) != 0 {
		t.Errorf("stopped a process that had already died: %v", h.stopped)
	}
}

func TestWatchdogStopsABridgeThatIsRunningButNotHealthy(t *testing.T) {
	h := newHarness(t)
	go func() {
		time.Sleep(20 * time.Millisecond)
		_ = MarkStarted(h.w.Marker, "n1")
	}()
	if err := h.w.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.expectOld()
	if len(h.stopped) != 1 || h.stopped[0] != os.Getpid() {
		t.Errorf("stopped = %v", h.stopped)
	}
}

func TestWatchdogIgnoresAnotherAttemptsMarker(t *testing.T) {
	h := newHarness(t)
	// A "healthy" left behind by an earlier update must not count.
	if err := MarkHealthy(h.w.Marker, "an-older-nonce"); err != nil {
		t.Fatal(err)
	}
	if err := h.w.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.expectOld()
}

func TestWatchdogWaitsForTheOldBridgeToQuit(t *testing.T) {
	h := newHarness(t)
	h.dead[100] = false
	go func() {
		time.Sleep(50 * time.Millisecond)
		h.mu.Lock()
		h.dead[100] = true
		h.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		_ = MarkHealthy(h.w.Marker, "n1")
	}()
	if err := h.w.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if who(t, h.app) != "new" {
		t.Error("the update did not finish")
	}
}

// quit() was already called, so a bridge that will not quit is stuck: end it,
// put the old app back and start it, so a bridge is running afterwards.
func TestWatchdogEndsAStuckOldBridgeAndStartsTheOldApp(t *testing.T) {
	h := newHarness(t)
	h.dead[100] = false // never quits on its own
	if err := h.w.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.expectOld()
	if len(h.stopped) != 1 || h.stopped[0] != 100 {
		t.Errorf("stopped = %v, want the old bridge", h.stopped)
	}
	if l := h.launched(); len(l) != 1 || l[0][0] != h.app {
		t.Errorf("launches = %v, want the old app once", l)
	}
}

// If the old app cannot be put back, run what is there rather than nothing, and
// keep the staging folder so the old app can be restored by hand.
func TestWatchdogStartsSomethingWhenTheSwapBackFails(t *testing.T) {
	h := newHarness(t)
	h.w.Exchange = func(string, string) error { return errors.New("not permitted") }
	err := h.w.Run(t.Context())
	if err == nil {
		t.Fatal("a failed swap back was reported as success")
	}
	if _, serr := os.Stat(h.stage); serr != nil {
		t.Error("the staging folder was removed although the old app was not put back")
	}
	if l := h.launched(); len(l) != 2 {
		t.Errorf("launches = %v, want the new app tried and then the app path again", l)
	}
	if o := h.outcome(); o.Result != "rolled_back" || !strings.Contains(o.Reason, "could not be put back") {
		t.Errorf("outcome = %+v", o)
	}
}

func TestWatchdogRefusesPathsOutsideItsOwnFolders(t *testing.T) {
	for name, mutate := range map[string]func(*Watchdog){
		"another staging folder": func(w *Watchdog) { w.StageDir = t.TempDir() },
		"a previous app elsewhere": func(w *Watchdog) {
			w.Previous = t.TempDir()
		},
		"a previous app that climbs out": func(w *Watchdog) {
			w.Previous = filepath.Join(w.StageDir, "..", "elsewhere")
		},
	} {
		h := newHarness(t)
		mutate(h.w)
		if err := h.w.Run(t.Context()); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if who(t, h.app) != "new" || len(h.launched()) != 0 || len(h.stopped) != 0 {
			t.Errorf("%s: it acted before refusing", name)
		}
	}
}

func TestWatchdogRollsBackWhenTheNewAppCannotBeOpened(t *testing.T) {
	h := newHarness(t)
	opened := 0
	h.w.Launch = func(context.Context, string, ...string) error {
		opened++
		if opened == 1 {
			return errors.New("no such app")
		}
		return nil
	}
	if err := h.w.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.expectOld()
	if opened != 2 {
		t.Errorf("opened %d times, want the failed try and the old app", opened)
	}
}

func TestWatchdogStopsWhenCancelled(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	h.dead[100] = false
	if err := h.w.Run(ctx); err == nil {
		t.Error("a cancelled watchdog reported success")
	}
}
