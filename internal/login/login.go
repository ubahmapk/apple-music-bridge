// Package login makes the app start when its owner logs in to the Mac.
//
// It writes one LaunchAgent that runs /usr/bin/open on the app bundle, so the
// app starts the same way as when someone double-clicks it. That keeps the
// macOS permissions (Automation, firewall rules) attached to the same app.
// Nothing is started when the setting is turned on: it takes effect at the next
// login.
package login

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Label names the LaunchAgent and its file.
const Label = "io.github.ubahmapk.apple-music-bridge"

// ErrNotBundled means the program is not running from an app bundle, so there
// is no app to start at login (for example under `go run`).
var ErrNotBundled = errors.New("not running from the app, so there is nothing to start at login")

// dir is where the LaunchAgent file goes. Tests change it.
var dir = func() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Library", "LaunchAgents")
}

// File is the full path of the LaunchAgent file.
func File() string { return filepath.Join(dir(), Label+".plist") }

// BundlePath returns the .app folder that contains the executable, or
// ErrNotBundled.
func BundlePath(exe string) (string, error) {
	const inside = ".app/Contents/MacOS/"
	i := strings.LastIndex(exe, inside)
	if i < 0 || strings.Contains(exe[i+len(inside):], "/") || i+len(inside) == len(exe) {
		return "", ErrNotBundled
	}
	return exe[:i+len(".app")], nil
}

// plist renders the LaunchAgent for the app at bundle.
func plist(bundle string) []byte {
	var esc bytes.Buffer
	_ = xml.EscapeText(&esc, []byte(bundle))
	return fmt.Appendf(nil, `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>/usr/bin/open</string>
		<string>-a</string>
		<string>%s</string>
	</array>
	<key>RunAtLoad</key><true/>
	<key>LimitLoadToSessionType</key><string>Aqua</string>
</dict>
</plist>
`, Label, esc.String())
}

// Enabled reports whether the LaunchAgent file exists.
func Enabled() bool {
	_, err := os.Stat(File())
	return err == nil
}

// Enable writes the LaunchAgent for the app at bundle. It replaces an older one.
func Enable(bundle string) error {
	//nolint:gosec // ~/Library/LaunchAgents is a standard 0755 folder
	if err := os.MkdirAll(dir(), 0o755); err != nil {
		return err
	}
	tmp := File() + ".tmp"
	//nolint:gosec // a LaunchAgent file is normally 0644; it holds no secret
	if err := os.WriteFile(tmp, plist(bundle), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, File())
}

// Disable removes the LaunchAgent file. It is not an error if there is none.
func Disable() error {
	if err := os.Remove(File()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Refresh rewrites the LaunchAgent when it is on but points at a different
// copy of the app, such as after the app was moved. It does nothing when the
// setting is off. It reports whether it changed the file.
func Refresh(bundle string) (bool, error) {
	if !Enabled() {
		return false, nil
	}
	have, err := os.ReadFile(File())
	if err != nil {
		return false, err
	}
	want := plist(bundle)
	if bytes.Equal(have, want) {
		return false, nil
	}
	return true, Enable(bundle)
}
