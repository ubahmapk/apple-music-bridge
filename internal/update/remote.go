package update

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"time"
)

// Status is what Companion is told about an update it asked for.
type Status struct {
	Stage   string `json:"stage"` // installing, restarting, updated or failed
	Version string `json:"version"`
	Message string `json:"message,omitempty"`
}

// Refusal is why an update was not started.
type Refusal struct{ Code, Message string }

func (r *Refusal) Error() string { return r.Code + ": " + r.Message }

// Remote installs an update that Companion asked for. It takes nothing from the
// request: the version and the files come from the project's latest release,
// and are checked as for an update chosen from the menu.
type Remote struct {
	Apply  Apply
	Guard  *Guard
	Check  func(ctx context.Context) (Result, error)
	New    func() (*Installer, error)
	Report func(Status)
	Quit   func()
	// Flush is how long the last report has to reach Companion before quitting.
	Flush time.Duration

	wg sync.WaitGroup
}

// Start checks for a newer release and, if there is one, installs it in the
// background under ctx. It returns the version being installed, or a *Refusal.
// ctx must outlive the request that asked.
func (r *Remote) Start(ctx context.Context) (string, error) {
	no := func(code, message string) (string, error) { return "", &Refusal{code, message} }
	if r.Apply.App == "" {
		return no("update_unavailable", "this bridge is not running from the app, so it cannot update itself")
	}
	done, ok := r.Guard.Begin()
	if !ok {
		return no("update_busy", "an update is already running")
	}
	running := false
	defer func() {
		if !running {
			done()
		}
	}()
	if _, kept := Leftover(r.Apply.App); kept {
		return no("update_pending", "an earlier update was never finished; remove the kept version from the menu on that Mac")
	}
	in, err := r.New()
	if err != nil {
		return no("update_unavailable", err.Error())
	}
	res, err := r.Check(ctx)
	if err != nil {
		return no("update_failed", err.Error())
	}
	switch {
	case res.Newer && !res.Installable():
		return no("update_unavailable", res.Latest+" is newer, but it has no signed app to install")
	case res.Unknown:
		return no("update_unavailable", res.Message())
	case !res.Installable():
		return no("up_to_date", res.Message())
	}
	if ctx.Err() != nil {
		return no("update_failed", "the bridge is quitting")
	}
	paths := PathsFor(r.Apply.Config)
	// Says after the restart that Companion asked, so no dialog is shown.
	if err := writeAtomic(paths.Remote, []byte(res.Version+"\n")); err != nil {
		return no("update_failed", err.Error())
	}
	running = true
	r.wg.Go(func() {
		defer done()
		r.Report(Status{Stage: "installing", Version: res.Version})
		if err := r.Apply.Run(ctx, in, res); err != nil {
			slog.Error("update not installed", "err", err)
			_ = os.Remove(paths.Remote)
			r.Report(Status{Stage: "failed", Version: res.Version, Message: err.Error()})
			return
		}
		slog.Info("update installed, restarting", "from", r.Apply.From, "to", res.Version)
		r.Report(Status{Stage: "restarting", Version: res.Version})
		time.Sleep(r.Flush)
		r.Quit()
	})
	return res.Version, nil
}

// Wait returns when no install is running.
func (r *Remote) Wait() { r.wg.Wait() }

// AskedRemotely reports whether Companion asked for the update whose result is
// waiting, without clearing that.
func AskedRemotely(config string) bool {
	_, err := os.Stat(PathsFor(config).Remote)
	return err == nil
}

// Finished is what to tell Companion about the outcome of an update it asked for.
func Finished(config string, o Outcome) Status {
	_ = os.Remove(PathsFor(config).Remote)
	if o.Result == "updated" {
		return Status{Stage: "updated", Version: o.To}
	}
	return Status{Stage: "failed", Version: o.To, Message: "the bridge went back to " + o.From + ": " + o.Reason}
}
