package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

type remoteRig struct {
	remote  *Remote
	app     string
	config  string
	stages  []string
	started int
	quit    int
}

// rig is a Remote whose release is signed by signer and trusted by trusted.
func rig(t *testing.T, ownKey bool) *remoteRig {
	t.Helper()
	pub, priv := keypair(t)
	if !ownKey {
		_, priv = keypair(t)
	}
	rel := newRelease(t, priv, "0.3.0", goodApp(BundleID, "0.3.0"))
	g := &remoteRig{app: appDir(t, t.TempDir(), "old"), config: filepath.Join(t.TempDir(), "config.toml")}
	g.remote = &Remote{
		Apply: Apply{App: g.app, Config: g.config, From: "0.2.0", Start: func(context.Context, *Watchdog) error {
			g.started++
			return nil
		}},
		Guard:  &Guard{},
		Check:  func(context.Context) (Result, error) { return rel.result(), nil },
		New:    func() (*Installer, error) { return rel.installer(pub), nil },
		Report: func(s Status) { g.stages = append(g.stages, s.Stage) },
		Quit:   func() { g.quit++ },
	}
	return g
}

func refusal(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Code
	}
	return ""
}

func TestRemoteInstalls(t *testing.T) {
	g := rig(t, true)
	v, err := g.remote.Start(t.Context())
	if err != nil || v != "0.3.0" {
		t.Fatal(v, err)
	}
	g.remote.Wait()
	if !slices.Equal(g.stages, []string{"installing", "restarting"}) || g.started != 1 || g.quit != 1 {
		t.Errorf("stages %v, watchdog %d, quit %d", g.stages, g.started, g.quit)
	}
	if !AskedRemotely(g.config) {
		t.Error("nothing records that Companion asked")
	}
}

func TestRemoteRefusesABadSignature(t *testing.T) {
	g := rig(t, false)
	if _, err := g.remote.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	g.remote.Wait()
	if !slices.Equal(g.stages, []string{"installing", "failed"}) || g.started != 0 || g.quit != 0 {
		t.Errorf("stages %v, watchdog %d, quit %d", g.stages, g.started, g.quit)
	}
	if who(t, g.app) != "old" || AskedRemotely(g.config) {
		t.Error("the app changed, or the request is still recorded")
	}
	if done, ok := g.remote.Guard.Begin(); !ok {
		t.Error("the guard was not released")
	} else {
		done()
	}
}

func TestRemoteRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(t *testing.T, g *remoteRig)
		want   string
	}{
		"not the app": {func(_ *testing.T, g *remoteRig) { g.remote.Apply.App = "" }, "update_unavailable"},
		"already running": {func(t *testing.T, g *remoteRig) {
			done, _ := g.remote.Guard.Begin()
			t.Cleanup(done)
		}, "update_busy"},
		"a kept folder": {func(t *testing.T, g *remoteRig) {
			dir := StageDir(g.app)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, pendingFile), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "update_pending"},
		"no update key": {func(_ *testing.T, g *remoteRig) {
			g.remote.New = func() (*Installer, error) { return nil, ErrNoKeys }
		}, "update_unavailable"},
		"nothing newer": {func(_ *testing.T, g *remoteRig) {
			g.remote.Check = func(context.Context) (Result, error) { return Result{Current: "0.3.0", Latest: "v0.3.0"}, nil }
		}, "up_to_date"},
		"GitHub unreachable": {func(_ *testing.T, g *remoteRig) {
			g.remote.Check = func(context.Context) (Result, error) { return Result{}, errors.New("no network") }
		}, "update_failed"},
	} {
		t.Run(name, func(t *testing.T) {
			g := rig(t, true)
			tc.change(t, g)
			_, err := g.remote.Start(t.Context())
			g.remote.Wait()
			if got := refusal(err); got != tc.want {
				t.Errorf("got %q (%v), want %q", got, err, tc.want)
			}
			if len(g.stages) != 0 || g.started != 0 || AskedRemotely(g.config) {
				t.Errorf("something happened: %v", g.stages)
			}
		})
	}
}

func TestFinishedReportsAndForgets(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.toml")
	for result, want := range map[string]string{"updated": "updated", "rolled_back": "failed"} {
		if err := writeAtomic(PathsFor(config).Remote, []byte("0.3.0\n")); err != nil {
			t.Fatal(err)
		}
		got := Finished(config, Outcome{From: "0.2.0", To: "0.3.0", Result: result, Reason: "r"})
		if got.Stage != want || got.Version != "0.3.0" || AskedRemotely(config) {
			t.Errorf("%s: %+v", result, got)
		}
	}
}

// Commands are held before the swap, and let go only if the install fails.
func TestApplyHoldsCommands(t *testing.T) {
	for name, fails := range map[string]bool{"installs": false, "helper will not start": true} {
		t.Run(name, func(t *testing.T) {
			g := rig(t, true)
			held, released := 0, 0
			g.remote.Apply.Hold = func() func() {
				if who(t, g.app) != "old" {
					t.Error("the app was swapped before commands were held")
				}
				held++
				return func() { released++ }
			}
			if fails {
				g.remote.Apply.Start = func(context.Context, *Watchdog) error { return errors.New("no") }
			}
			if _, err := g.remote.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			g.remote.Wait()
			if want := map[bool]int{true: 1}[fails]; held != 1 || released != want {
				t.Errorf("held %d, released %d", held, released)
			}
		})
	}
}
