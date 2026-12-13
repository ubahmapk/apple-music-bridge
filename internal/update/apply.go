package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
)

// Guard lets one install run at a time, whether the menu or Companion asked.
type Guard struct{ mu sync.Mutex }

// Begin claims the guard. The caller calls done when its install is over.
func (g *Guard) Begin() (done func(), ok bool) {
	if !g.mu.TryLock() {
		return nil, false
	}
	return g.mu.Unlock, true
}

// HalfDone is an install that changed the app and could not change it back.
type HalfDone struct{ Err error }

func (e *HalfDone) Error() string {
	return "the update could not be finished or undone; the old version is in the folder " + stageName + " next to the app: " + e.Err.Error()
}

func (e *HalfDone) Unwrap() error { return e.Err }

// Apply downloads, checks and swaps in a release and starts the watchdog. The
// caller quits when it returns nil.
type Apply struct {
	App, Config, From string
	// Hold, if set, is called once the download has been checked and before
	// anything changes. It returns when the bridge is idle; release is called
	// only if the install then fails.
	Hold func() (release func())
	// Start runs the watchdog; nil means WatchdogCommand.
	Start func(ctx context.Context, w *Watchdog) error
}

// Run installs r. On any error but HalfDone nothing was changed.
func (a Apply) Run(ctx context.Context, in *Installer, r Result) (err error) {
	start := a.Start
	if start == nil {
		start = WatchdogCommand
	}
	st, err := in.Stage(ctx, a.App, r)
	if err != nil {
		return err
	}
	if a.Hold != nil {
		// Before the helper starts: it gives the old bridge only 30 s to quit.
		release := a.Hold()
		defer func() {
			if err != nil {
				release()
			}
		}()
	}
	// Quit may have been chosen while waiting; past the swap it cannot be.
	if err := ctx.Err(); err != nil {
		_ = os.RemoveAll(st.Dir)
		return err
	}
	nonce, err := NewNonce()
	if err != nil {
		_ = os.RemoveAll(st.Dir)
		return err
	}
	if err := Swap(a.App, st); err != nil {
		return err
	}
	paths := PathsFor(a.Config)
	w := &Watchdog{
		App: a.App, Previous: st.App, StageDir: st.Dir, Marker: paths.Marker, Nonce: nonce,
		Outcome: paths.Outcome, Config: a.Config, From: a.From, To: r.Version, WaitPID: os.Getpid(),
	}
	if err := start(ctx, w); err != nil {
		// Nothing can bring the new version up or take it back, so undo the swap now.
		if xerr := Exchange(a.App, st.App); xerr != nil {
			return &HalfDone{errors.Join(err, xerr)}
		}
		_ = os.RemoveAll(st.Dir)
		return fmt.Errorf("starting the update helper: %w", err)
	}
	return nil
}
