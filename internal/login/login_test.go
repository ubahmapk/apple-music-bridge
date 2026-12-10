package login

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func useTempDir(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	old := dir
	dir = func() string { return filepath.Join(d, "LaunchAgents") }
	t.Cleanup(func() { dir = old })
	return d
}

func TestBundlePath(t *testing.T) {
	good := map[string]string{
		"/Applications/Apple Music Bridge.app/Contents/MacOS/apple-music-bridge":    "/Applications/Apple Music Bridge.app",
		"/Users/me/dist/Apple Music Bridge.app/Contents/MacOS/apple-music-bridge":   "/Users/me/dist/Apple Music Bridge.app",
		"/Volumes/a.app/b/Apple Music Bridge.app/Contents/MacOS/apple-music-bridge": "/Volumes/a.app/b/Apple Music Bridge.app",
	}
	for exe, want := range good {
		got, err := BundlePath(exe)
		if err != nil || got != want {
			t.Errorf("BundlePath(%q) = %q, %v; want %q", exe, got, err, want)
		}
	}
	for _, exe := range []string{
		"/usr/local/bin/apple-music-bridge",
		"/tmp/go-build123/exe/apple-music-bridge",
		"/Applications/X.app/Contents/MacOS/",
		"/Applications/X.app/Contents/MacOS/sub/dir",
		"",
	} {
		if got, err := BundlePath(exe); !errors.Is(err, ErrNotBundled) {
			t.Errorf("BundlePath(%q) = %q, %v; want ErrNotBundled", exe, got, err)
		}
	}
}

func TestEnableDisableRoundTrip(t *testing.T) {
	useTempDir(t)
	if Enabled() {
		t.Fatal("enabled before anything was written")
	}
	if err := Disable(); err != nil {
		t.Fatalf("disabling when off: %v", err)
	}
	if err := Enable("/Applications/Apple Music Bridge.app"); err != nil {
		t.Fatal(err)
	}
	if !Enabled() {
		t.Fatal("not enabled after Enable")
	}
	b, err := os.ReadFile(File())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{Label, "/usr/bin/open", "<string>-a</string>", "/Applications/Apple Music Bridge.app", "RunAtLoad"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("plist lacks %q:\n%s", want, b)
		}
	}
	if matches, _ := filepath.Glob(File() + ".tmp"); len(matches) != 0 {
		t.Errorf("left a temporary file behind: %v", matches)
	}
	if err := Disable(); err != nil {
		t.Fatal(err)
	}
	if Enabled() {
		t.Fatal("still enabled after Disable")
	}
}

func TestPlistEscapesThePath(t *testing.T) {
	b := string(plist(`/Users/a&b/<x>/Apple Music Bridge.app`))
	if strings.Contains(b, "a&b") || strings.Contains(b, "<x>") {
		t.Errorf("path not escaped:\n%s", b)
	}
	if !strings.Contains(b, "a&amp;b") || !strings.Contains(b, "&lt;x&gt;") {
		t.Errorf("escaped form missing:\n%s", b)
	}
}

func TestRefresh(t *testing.T) {
	useTempDir(t)
	if changed, err := Refresh("/A.app"); changed || err != nil || Enabled() {
		t.Fatalf("Refresh while off: changed=%v err=%v enabled=%v", changed, err, Enabled())
	}
	if err := Enable("/A.app"); err != nil {
		t.Fatal(err)
	}
	if changed, err := Refresh("/A.app"); changed || err != nil {
		t.Fatalf("Refresh with the same path: changed=%v err=%v", changed, err)
	}
	changed, err := Refresh("/B.app")
	if !changed || err != nil {
		t.Fatalf("Refresh after a move: changed=%v err=%v", changed, err)
	}
	b, _ := os.ReadFile(File())
	if !strings.Contains(string(b), "/B.app") || strings.Contains(string(b), "/A.app") {
		t.Errorf("not rewritten:\n%s", b)
	}
}
