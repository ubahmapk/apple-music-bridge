package update

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// Watchdog starts the new bridge once the old one has quit, waits for it to say
// it is healthy, and puts the old one back if it does not. It runs as a
// separate program (the old bridge, from its folder in the staging area), so
// it does not depend on the new build working.
type Watchdog struct {
	App      string // the app's path, which now holds the new app
	Previous string // where the old app waits
	StageDir string
	Marker   string
	Nonce    string
	Outcome  string // file to record the result in
	Config   string // the settings file the old bridge used, passed on to the new one
	From, To string
	WaitPID  int // the old bridge; the new one is not started until it has quit

	WaitExit time.Duration // how long to wait for the old bridge to quit
	Timeout  time.Duration // how long the new bridge has to become healthy
	Poll     time.Duration

	// These are replaced in tests.
	Launch   func(ctx context.Context, app string, args ...string) error
	Exchange func(a, b string) error
	Alive    func(pid int) bool
	Stop     func(pid int)
}

// NewWatchdog fills in the real behaviour and the usual limits.
func NewWatchdog() *Watchdog {
	return &Watchdog{
		WaitExit: 30 * time.Second,
		Timeout:  90 * time.Second,
		Poll:     500 * time.Millisecond,
		Launch:   launch,
		Exchange: Exchange,
		Alive:    alive,
		Stop:     stop,
	}
}

func launch(ctx context.Context, app string, args ...string) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/open", append([]string{"-n", app}, args...)...) //nolint:gosec // app is the program's own path; no shell is involved
	return cmd.Run()
}

func alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM) // EPERM: it exists but is not ours
}

// stop asks a process to quit and, if it will not, ends it.
func stop(pid int) {
	if pid <= 0 {
		return
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	for range 6 {
		time.Sleep(500 * time.Millisecond)
		if !alive(pid) {
			return
		}
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

// Run does the whole job and returns when the update is settled either way.
func (w *Watchdog) Run(ctx context.Context) error {
	if err := w.checkPaths(); err != nil {
		return err
	}
	start := time.Now()
	for w.Alive(w.WaitPID) {
		if time.Since(start) > w.WaitExit {
			// quit() was already called, so this bridge is stuck. End it: the
			// new one cannot take its port while it runs, and the rollback
			// starts a bridge again.
			w.Stop(w.WaitPID)
			return w.rollback(ctx, "the old bridge did not quit", 0, true)
		}
		if err := sleep(ctx, w.Poll); err != nil {
			return err
		}
	}

	_ = os.Remove(w.Marker)
	slog.Info("starting the new bridge", "from", w.From, "to", w.To)
	args := []string{"--args", "--update-marker", w.Marker, "--update-nonce", w.Nonce}
	if w.Config != "" {
		args = append(args, "--config", w.Config)
	}
	if err := w.Launch(ctx, w.App, args...); err != nil {
		return w.rollback(ctx, "the new bridge could not be opened: "+err.Error(), 0, true)
	}

	// time.Since uses a clock that stands still while the Mac sleeps, so a
	// sleep does not use up the new bridge's time.
	start = time.Now()
	var pid int
	for {
		m := ReadMarker(w.Marker, w.Nonce)
		if m.PID != 0 {
			pid = m.PID
		}
		switch {
		case m.Healthy:
			return w.succeed()
		case m.Failed:
			return w.rollback(ctx, "the new bridge could not start", pid, true)
		case pid != 0 && !w.Alive(pid):
			return w.rollback(ctx, "the new bridge stopped before it was working", pid, true)
		case time.Since(start) > w.Timeout:
			return w.rollback(ctx, fmt.Sprintf("the new bridge was not working after %d seconds", int(w.Timeout.Seconds())), pid, true)
		}
		if err := sleep(ctx, w.Poll); err != nil {
			return err
		}
	}
}

// checkPaths makes sure the watchdog only touches this app and its own staging
// folder, whatever arguments it was started with.
func (w *Watchdog) checkPaths() error {
	if w.StageDir != StageDir(w.App) {
		return fmt.Errorf("the staging folder %q is not the one for %q", w.StageDir, w.App)
	}
	rel, err := filepath.Rel(w.StageDir, w.Previous)
	if err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("the previous app %q is not inside the staging folder", w.Previous)
	}
	return nil
}

func (w *Watchdog) succeed() error {
	slog.Info("update finished", "from", w.From, "to", w.To)
	_ = WriteOutcome(w.Outcome, Outcome{At: time.Now(), From: w.From, To: w.To, Result: "updated"})
	return os.RemoveAll(w.StageDir)
}

// rollback puts the old app back at the app's path. If relaunch is set it also
// starts it, after stopping the new bridge (pid, if known).
func (w *Watchdog) rollback(ctx context.Context, reason string, pid int, relaunch bool) error {
	slog.Error("update failed, going back to the previous version", "reason", reason, "from", w.From, "to", w.To)
	if pid != 0 && w.Alive(pid) {
		w.Stop(pid)
	}
	if err := w.Exchange(w.App, w.Previous); err != nil {
		slog.Error("could not put the previous version back", "err", err)
		_ = WriteOutcome(w.Outcome, Outcome{At: time.Now(), From: w.From, To: w.To, Result: "rolled_back", Reason: reason + "; the previous version could not be put back: " + err.Error()})
		if relaunch {
			// A bridge that is not fully trusted is better than none. The staging
			// folder is kept so the old app can be put back by hand.
			if lerr := w.Launch(ctx, w.App, w.configArgs()...); lerr != nil {
				slog.Error("could not start any version", "err", lerr)
			}
		}
		return fmt.Errorf("putting the previous version back: %w", err)
	}
	_ = WriteOutcome(w.Outcome, Outcome{At: time.Now(), From: w.From, To: w.To, Result: "rolled_back", Reason: reason})
	if relaunch {
		if err := w.Launch(ctx, w.App, w.configArgs()...); err != nil {
			slog.Error("could not start the previous version", "err", err)
		}
	}
	return os.RemoveAll(w.StageDir)
}

// configArgs are the arguments for starting a bridge with no update marker.
func (w *Watchdog) configArgs() []string {
	if w.Config == "" {
		return nil
	}
	return []string{"--args", "--config", w.Config}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// WatchdogArgs is the command line of the update-watchdog subcommand.
func WatchdogArgs(w *Watchdog) []string {
	return []string{"update-watchdog",
		"--app", w.App, "--previous", w.Previous, "--stage", w.StageDir,
		"--marker", w.Marker, "--nonce", w.Nonce, "--outcome", w.Outcome, "--config", w.Config,
		"--from", w.From, "--to", w.To, "--wait-pid", strconv.Itoa(w.WaitPID)}
}

// WatchdogCommand is how the old bridge starts the watchdog: its own program, a
// subcommand, fixed arguments, no shell.
func WatchdogCommand(ctx context.Context, w *Watchdog) error {
	exe := filepath.Join(w.Previous, "Contents", "MacOS", "apple-music-bridge")
	cmd := exec.CommandContext(context.WithoutCancel(ctx), exe, WatchdogArgs(w)...) //nolint:gosec // exe is inside the folder this program just made
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not start the update helper: %w", err)
	}
	return cmd.Process.Release()
}
