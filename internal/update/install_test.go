package update

import (
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStageAndSwap(t *testing.T) {
	pub, priv := keypair(t)
	rel := newRelease(t, priv, "0.3.0", goodApp(BundleID, "0.3.0"))
	parent := t.TempDir()
	app := appDir(t, parent, "old")

	st, err := rel.installer(pub).Stage(t.Context(), app, rel.result())
	if err != nil {
		t.Fatal(err)
	}
	if who(t, app) != "old" {
		t.Fatal("staging changed the installed app")
	}
	if filepath.Dir(filepath.Dir(st.App)) != StageDir(app) || st.Version != "0.3.0" {
		t.Errorf("staged = %+v", st)
	}

	if err := Swap(app, st); err != nil {
		t.Fatal(err)
	}
	// The path holds the new app, and the old one waits in the staging folder.
	if _, err := os.Stat(filepath.Join(app, "Contents", "MacOS", "apple-music-bridge")); err != nil {
		t.Errorf("the app's path does not hold the new app: %v", err)
	}
	if who(t, st.App) != "old" {
		t.Errorf("the old app was not kept at %s", st.App)
	}
	if prev, ok := Leftover(app); !ok || prev != st.App {
		t.Errorf("Leftover = %q %v", prev, ok)
	}
}

func TestStageRefuses(t *testing.T) {
	pub, priv := keypair(t)
	otherPub, otherPriv := keypair(t)
	_ = otherPub

	cases := []struct {
		name  string
		build func(t *testing.T) (*release, *Installer)
		want  string
	}{
		{"signed by another key", func(t *testing.T) (*release, *Installer) {
			r := newRelease(t, otherPriv, "0.3.0", goodApp(BundleID, "0.3.0"))
			return r, r.installer(pub)
		}, "signature"},
		{"a zip that was changed after signing", func(t *testing.T) (*release, *Installer) {
			r := newRelease(t, priv, "0.3.0", goodApp(BundleID, "0.3.0"))
			r.zip = append(r.zip, 'x')
			return r, r.installer(pub)
		}, "signature"},
		{"no keys in this build", func(t *testing.T) (*release, *Installer) {
			r := newRelease(t, priv, "0.3.0", goodApp(BundleID, "0.3.0"))
			return r, r.installer()
		}, "no update key"},
		{"another app", func(t *testing.T) (*release, *Installer) {
			r := newRelease(t, priv, "0.3.0", goodApp("com.example.other", "0.3.0"))
			return r, r.installer(pub)
		}, "different app"},
		{"a version that differs from the release", func(t *testing.T) (*release, *Installer) {
			r := newRelease(t, priv, "0.3.0", goodApp(BundleID, "0.9.9"))
			return r, r.installer(pub)
		}, "not \"0.3.0\""},
		{"an app macOS rejects", func(t *testing.T) (*release, *Installer) {
			r := newRelease(t, priv, "0.3.0", goodApp(BundleID, "0.3.0"))
			in := r.installer(pub)
			in.Codesign = fakeTool(t, 1, "a sealed resource is missing")
			return r, in
		}, "own signature"},
		{"files from somewhere else", func(t *testing.T) (*release, *Installer) {
			r := newRelease(t, priv, "0.3.0", goodApp(BundleID, "0.3.0"))
			in := r.installer(pub)
			in.Prefix = "https://github.com/ubahmapk/apple-music-bridge/releases/download/"
			return r, in
		}, "not from this project"},
		{"a zip with something extra in it", func(t *testing.T) (*release, *Installer) {
			r := newRelease(t, priv, "0.3.0", append(goodApp(BundleID, "0.3.0"), entry{name: "__MACOSX/x", body: "x"}))
			return r, r.installer(pub)
		}, "outside"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rel, in := c.build(t)
			app := appDir(t, t.TempDir(), "old")
			_, err := in.Stage(t.Context(), app, rel.result())
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want it to mention %q", err, c.want)
			}
			if who(t, app) != "old" {
				t.Error("a refused update changed the installed app")
			}
			if _, err := os.Stat(StageDir(app)); err == nil {
				t.Error("a refused update left its staging folder behind")
			}
		})
	}
}

func TestStageNeedsAnInstallableRelease(t *testing.T) {
	pub, priv := keypair(t)
	rel := newRelease(t, priv, "0.3.0", goodApp(BundleID, "0.3.0"))
	app := appDir(t, t.TempDir(), "old")
	for name, mutate := range map[string]func(*Result){
		"not newer":     func(r *Result) { r.Newer = false },
		"no signature":  func(r *Result) { r.SigURL = "" },
		"no app":        func(r *Result) { r.ZipURL = "" },
		"zero everyone": func(r *Result) { *r = Result{} },
	} {
		r := rel.result()
		mutate(&r)
		if _, err := rel.installer(pub).Stage(t.Context(), app, r); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestStageNeedsAWritableFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	pub, priv := keypair(t)
	rel := newRelease(t, priv, "0.3.0", goodApp(BundleID, "0.3.0"))
	parent := t.TempDir()
	app := appDir(t, parent, "old")
	if err := os.Chmod(parent, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })
	_, err := rel.installer(pub).Stage(t.Context(), app, rel.result())
	if err == nil || !strings.Contains(err.Error(), "not writable") {
		t.Errorf("err = %v", err)
	}
}

func TestStageStopsAtAnUnfinishedUpdate(t *testing.T) {
	pub, priv := keypair(t)
	rel := newRelease(t, priv, "0.3.0", goodApp(BundleID, "0.3.0"))
	app := appDir(t, t.TempDir(), "old")
	if err := os.Mkdir(StageDir(app), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(StageDir(app), pendingFile), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rel.installer(pub).Stage(t.Context(), app, rel.result()); err == nil || !strings.Contains(err.Error(), "never finished") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(StageDir(app), pendingFile)); err != nil {
		t.Error("the unfinished update's folder was touched")
	}
}

func TestStageReplacesStaleLeftovers(t *testing.T) {
	pub, priv := keypair(t)
	rel := newRelease(t, priv, "0.3.0", goodApp(BundleID, "0.3.0"))
	app := appDir(t, t.TempDir(), "old")
	if err := os.Mkdir(StageDir(app), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(StageDir(app), "update.zip"), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rel.installer(pub).Stage(t.Context(), app, rel.result()); err != nil {
		t.Fatalf("a stale staging folder blocked the update: %v", err)
	}
}

func TestDownloadLimits(t *testing.T) {
	old := maxZip
	t.Cleanup(func() { maxZip = old })
	pub, priv := keypair(t)
	rel := newRelease(t, priv, "0.3.0", goodApp(BundleID, "0.3.0"))
	maxZip = 100
	app := appDir(t, t.TempDir(), "old")
	if _, err := rel.installer(pub).Stage(t.Context(), app, rel.result()); err == nil || !strings.Contains(err.Error(), "larger") {
		t.Errorf("err = %v", err)
	}
}

func TestClientRefusesPlainHTTPRedirects(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("x")) }))
	t.Cleanup(plain.Close)
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL, http.StatusFound)
	}))
	t.Cleanup(tls.Close)
	c := tls.Client()
	c.CheckRedirect = httpsOnly
	if _, err := fetch(t.Context(), c, tls.URL, &strings.Builder{}, 100); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Errorf("err = %v", err)
	}
	if _, err := fetch(t.Context(), c, "http://example.com/x", &strings.Builder{}, 100); err == nil {
		t.Error("a plain http address was accepted")
	}
}

func TestRedirectLimit(t *testing.T) {
	via := make([]*http.Request, 5)
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.com", nil)
	if err := httpsOnly(req, via); err == nil {
		t.Error("a sixth redirect was allowed")
	}
	if err := httpsOnly(req, via[:2]); err != nil {
		t.Errorf("a short https chain was refused: %v", err)
	}
}

var _ ed25519.PublicKey // keep the import honest if cases above change
