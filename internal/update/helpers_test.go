package update

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// entry is one thing in a test zip.
type entry struct {
	name string
	body string
	mode os.FileMode // 0 means a regular 0644 file
}

func infoPlist(id, version string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key><string>Apple Music Bridge</string>
	<key>CFBundleIdentifier</key><string>` + id + `</string>
	<key>CFBundleShortVersionString</key><string>` + version + `</string>
	<key>LSUIElement</key><true/>
</dict>
</plist>
`
}

// goodApp is a minimal release app.
func goodApp(id, version string) []entry {
	return []entry{
		{name: AppName + "/", mode: os.ModeDir | 0o755},
		{name: AppName + "/Contents/", mode: os.ModeDir | 0o755},
		{name: AppName + "/Contents/Info.plist", body: infoPlist(id, version)},
		{name: AppName + "/Contents/MacOS/apple-music-bridge", body: "#!/bin/sh\nexit 0\n", mode: 0o755},
	}
}

func zipBytes(t *testing.T, entries []entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode == 0 {
			h.SetMode(0o644)
		} else {
			h.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeZip(t *testing.T, entries []entry) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x.zip")
	if err := os.WriteFile(p, zipBytes(t, entries), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// release is a fake GitHub that serves a signed release over https.
type release struct {
	srv     *httptest.Server
	zip     []byte
	sig     []byte
	version string
}

func newRelease(t *testing.T, priv ed25519.PrivateKey, version string, entries []entry) *release {
	t.Helper()
	r := &release{version: version, zip: zipBytes(t, entries)}
	r.sig = Sign(priv, version, sha256.Sum256(r.zip))
	r.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("User-Agent") != "apple-music-bridge" || req.Header.Get("Authorization") != "" {
			t.Errorf("request carries more than the client name: %v", req.Header)
		}
		switch {
		case strings.HasSuffix(req.URL.Path, ".zip"):
			_, _ = w.Write(r.zip)
		case strings.HasSuffix(req.URL.Path, ".sig"):
			_, _ = w.Write(r.sig)
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *release) result() Result {
	base := r.srv.URL + "/"
	return Result{
		Current: "0.2.0", Latest: "v" + r.version, Version: r.version, Newer: true,
		ZipURL: base + ZipName(r.version), SigURL: base + ZipName(r.version) + ".sig",
	}
}

func (r *release) installer(keys ...ed25519.PublicKey) *Installer {
	return &Installer{Client: r.srv.Client(), Keys: keys, Codesign: fakeTool(nil, 0, ""), Prefix: r.srv.URL + "/"}
}

// fakeTool writes a tiny script that prints out and exits with code, standing in
// for a macOS program.
func fakeTool(t *testing.T, code int, out string) string {
	if t != nil {
		t.Helper()
	}
	dir, err := os.MkdirTemp("", "fake")
	if err != nil {
		panic(err)
	}
	p := filepath.Join(dir, "tool")
	script := "#!/bin/sh\necho '" + out + "'\nexit " + string(rune('0'+code)) + "\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		panic(err)
	}
	if t != nil {
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
	}
	return p
}

func keypair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

// appDir makes a folder that stands in for an installed app and returns its path.
func appDir(t *testing.T, parent, content string) string {
	t.Helper()
	p := filepath.Join(parent, AppName)
	if err := os.MkdirAll(filepath.Join(p, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "Contents", "who"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func who(t *testing.T, app string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(app, "Contents", "who"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
