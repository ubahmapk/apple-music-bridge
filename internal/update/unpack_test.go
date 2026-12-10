package update

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnpackGoodApp(t *testing.T) {
	dest := t.TempDir()
	if err := Unpack(writeZip(t, goodApp(BundleID, "0.3.0")), dest); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dest, AppName, "Contents", "MacOS", "apple-music-bridge")
	st, err := os.Stat(exe)
	if err != nil || st.Mode()&0o100 == 0 {
		t.Errorf("the program is missing or not executable: %v %v", st, err)
	}
	id, v, err := bundleInfo(filepath.Join(dest, AppName))
	if err != nil || id != BundleID || v != "0.3.0" {
		t.Errorf("bundleInfo = %q %q %v", id, v, err)
	}
}

func TestUnpackRefuses(t *testing.T) {
	app := goodApp(BundleID, "0.3.0")
	cases := []struct {
		name string
		add  []entry
		want string
	}{
		{"a file outside the app", []entry{{name: "evil.txt", body: "x"}}, "outside"},
		{"a mac archive folder", []entry{{name: "__MACOSX/._x", body: "x"}}, "outside"},
		{"a path that climbs out", []entry{{name: AppName + "/../../evil", body: "x"}}, "outside"},
		{"an absolute path", []entry{{name: "/etc/evil", body: "x"}}, "unsafe"},
		{"a backslash", []entry{{name: AppName + "\\evil", body: "x"}}, "unsafe"},
		{"a symlink", []entry{{name: AppName + "/Contents/link", body: "/etc", mode: os.ModeSymlink | 0o777}}, "link"},
		{"the same name in another case", []entry{{name: strings.ToUpper(AppName) + "/Contents/INFO.PLIST", body: "x"}}, "outside"},
		{"the same file twice", []entry{{name: AppName + "/Contents/Info.plist", body: "x"}}, "twice"},
		{"a different case twice", []entry{{name: AppName + "/Contents/info.plist", body: "x"}}, "twice"},
	}
	for _, c := range cases {
		dest := t.TempDir()
		err := Unpack(writeZip(t, append(append([]entry{}, app...), c.add...)), dest)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want it to mention %q", c.name, err, c.want)
		}
	}
}

func TestUnpackNeedsTheProgram(t *testing.T) {
	for name, entries := range map[string][]entry{
		"no program": {{name: AppName + "/Contents/Info.plist", body: "x"}},
		"not executable": {
			{name: AppName + "/Contents/MacOS/apple-music-bridge", body: "x", mode: 0o644},
		},
	} {
		if err := Unpack(writeZip(t, entries), t.TempDir()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := Unpack(filepath.Join(t.TempDir(), "missing.zip"), t.TempDir()); err == nil {
		t.Error("a missing file was accepted")
	}
	notZip := filepath.Join(t.TempDir(), "x.zip")
	if err := os.WriteFile(notZip, []byte("not a zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Unpack(notZip, t.TempDir()); err == nil {
		t.Error("a file that is not a zip was accepted")
	}
}

func TestUnpackLimits(t *testing.T) {
	oldEntries, oldBytes := maxEntries, maxUnpacked
	t.Cleanup(func() { maxEntries, maxUnpacked = oldEntries, oldBytes })

	maxEntries = 3
	if err := Unpack(writeZip(t, goodApp(BundleID, "0.3.0")), t.TempDir()); err == nil {
		t.Error("too many entries were accepted")
	}
	maxEntries = 500

	// Counted from what is really written, not from the size the zip claims.
	maxUnpacked = 10
	big := append(goodApp(BundleID, "0.3.0"), entry{name: AppName + "/Contents/big", body: strings.Repeat("a", 100)})
	if err := Unpack(writeZip(t, big), t.TempDir()); err == nil {
		t.Error("an oversized unpack was accepted")
	}
}

func TestBundleInfo(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	plist := filepath.Join(dir, "Contents", "Info.plist")
	if err := os.WriteFile(plist, []byte(infoPlist("com.example.x", "1.2.3")), 0o600); err != nil {
		t.Fatal(err)
	}
	if id, v, err := bundleInfo(dir); err != nil || id != "com.example.x" || v != "1.2.3" {
		t.Errorf("bundleInfo = %q %q %v", id, v, err)
	}
	if err := os.WriteFile(plist, []byte("<plist><dict><key>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if id, _, err := bundleInfo(dir); err == nil && id != "" {
		t.Errorf("a broken plist gave %q", id)
	}
	if _, _, err := bundleInfo(filepath.Join(dir, "nowhere")); err == nil {
		t.Error("a missing plist was accepted")
	}
}
