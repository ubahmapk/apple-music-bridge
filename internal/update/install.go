package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Installer downloads and checks a release. It changes nothing about the
// running app; Swap does that.
type Installer struct {
	Client *http.Client
	Keys   []ed25519.PublicKey
	// Codesign is the macOS tool that checks an app's own signature.
	Codesign string
	// Prefix is where downloads must come from. Tests point it elsewhere.
	Prefix string
}

// NewInstaller returns an installer with the built-in keys. It fails with
// ErrNoKeys when this build has none.
func NewInstaller() (*Installer, error) {
	keys, err := TrustedKeys()
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return nil, ErrNoKeys
	}
	return &Installer{Client: NewClient(), Keys: keys, Codesign: "/usr/bin/codesign", Prefix: DownloadPrefix}, nil
}

// Staged is a new app that has been downloaded and checked, waiting to be
// swapped in.
type Staged struct {
	Dir     string // the staging folder, next to the app
	App     string // the new app, inside Dir
	Version string
}

// Stage downloads the release, checks its signature and contents, and leaves
// the new app ready in a folder next to app. Any failure removes the folder.
func (in *Installer) Stage(ctx context.Context, app string, r Result) (st Staged, err error) {
	if len(in.Keys) == 0 {
		return st, ErrNoKeys
	}
	if !r.Installable() {
		return st, errors.New("that release has no signed app to install")
	}
	if !strings.HasPrefix(r.ZipURL, in.Prefix) || !strings.HasPrefix(r.SigURL, in.Prefix) {
		return st, errors.New("the release files are not from this project's releases")
	}
	dir := StageDir(app)
	if _, statErr := os.Stat(filepath.Join(dir, pendingFile)); statErr == nil {
		return st, pendingErr(dir)
	}
	if err = os.RemoveAll(dir); err != nil {
		return st, err
	}
	if err = os.Mkdir(dir, 0o700); err != nil {
		return st, fmt.Errorf("the folder that holds the app is not writable by this user, so the bridge cannot update itself there: %w", err)
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()

	var sig bytes.Buffer
	if _, err = fetch(ctx, in.Client, r.SigURL, &sig, maxSig); err != nil {
		return st, err
	}
	zipPath := filepath.Join(dir, "update.zip")
	f, err := os.OpenFile(zipPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // dir was just made by this program
	if err != nil {
		return st, err
	}
	digest, err := fetch(ctx, in.Client, r.ZipURL, f, maxZip)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return st, err
	}
	if err = Verify(in.Keys, r.Version, digest, sig.Bytes()); err != nil {
		return st, err
	}

	unpacked := filepath.Join(dir, "new")
	if err = os.Mkdir(unpacked, 0o700); err != nil {
		return st, err
	}
	if err = Unpack(zipPath, unpacked); err != nil {
		return st, err
	}
	newApp := filepath.Join(unpacked, AppName)
	id, version, err := bundleInfo(newApp)
	if err != nil {
		return st, err
	}
	if id != BundleID {
		err = fmt.Errorf("the update is for a different app (%q)", id)
		return st, err
	}
	if version != r.Version {
		err = fmt.Errorf("the update says it is version %q, not %q", version, r.Version)
		return st, err
	}
	check := exec.CommandContext(ctx, in.Codesign, "--verify", "--strict", "--deep", newApp) //nolint:gosec // Codesign is set by the program, never by input
	if out, cerr := check.CombinedOutput(); cerr != nil {
		err = fmt.Errorf("macOS does not accept the new app's own signature: %s", strings.TrimSpace(string(out)))
		return st, err
	}
	_ = os.Remove(zipPath)
	return Staged{Dir: dir, App: newApp, Version: r.Version}, nil
}

// Swap puts the staged app at the app's path and the old app in its place in
// the staging folder, in one step. The path holds a whole app before and after.
func Swap(app string, st Staged) error {
	if err := os.WriteFile(filepath.Join(st.Dir, pendingFile), []byte(st.Version+"\n"), 0o600); err != nil {
		_ = os.RemoveAll(st.Dir)
		return err
	}
	if err := Exchange(st.App, app); err != nil {
		_ = os.RemoveAll(st.Dir)
		return err
	}
	return nil
}
