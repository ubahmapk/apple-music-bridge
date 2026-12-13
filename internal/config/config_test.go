package config

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseList(t *testing.T) {
	got, err := ParseList(" 192.0.2.10, ::ffff:192.0.2.11 ,192.0.2.10")
	if err != nil || !slices.Equal(got, []string{"192.0.2.10", "192.0.2.11"}) {
		t.Fatalf("got %v err %v", got, err)
	}
	for _, bad := range []string{"192.0.2.0/24", "0.0.0.0", "::", "224.0.0.1", "255.255.255.255", "fe80::1%en0", "companion.local", "192.0.2.10,nope"} {
		if _, err := ParseList(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestAllows(t *testing.T) {
	c := Default()
	c.Allow = []string{"192.0.2.10"}
	for addr, want := range map[string]bool{
		"127.0.0.1": true, "::1": true, "::ffff:127.0.0.1": true,
		"192.0.2.10": true, "::ffff:192.0.2.10": true, "192.0.2.11": false, "2001:db8::1": false,
	} {
		if got := c.Allows(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s: got %v", addr, got)
		}
	}
}

func TestSaveAndLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.toml")
	if c, err := Load(path); err != nil || c.Listen != Default().Listen || !c.AllowControl {
		t.Fatalf("missing file: %+v %v", c, err)
	}
	want := Config{Listen: "127.0.0.1:9000", Allow: []string{"192.0.2.10"}, AllowControl: false}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil || got.Listen != want.Listen || got.AllowControl || !slices.Equal(got.Allow, want.Allow) {
		t.Fatalf("got %+v err %v", got, err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode().Perm())
	}
}

func TestBadFileKeepsLastGoodSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := Save(path, Config{Listen: "127.0.0.1:8765", Allow: []string{"192.0.2.10"}}); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"not toml [", `allow = ["0.0.0.0"]`, `alow_control = false`} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if s.Reload() == nil || s.Err() == nil {
			t.Errorf("%q accepted", bad)
		}
		if got := s.Get(); got.AllowControl || !slices.Equal(got.Allow, []string{"192.0.2.10"}) {
			t.Errorf("%q changed settings: %+v", bad, got)
		}
		if s.Update(func(c *Config) { c.AllowControl = true }) == nil {
			t.Errorf("%q was overwritten", bad)
		}
	}
	if _, err := Open(path); err == nil {
		t.Error("opened a bad file")
	}
}

func TestWatchSeesAtomicReplace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := s.Watch(ctx, func(error) {}); err != nil {
		t.Fatal(err)
	}
	for _, addr := range []string{"192.0.2.20", "192.0.2.21"} {
		if err := Save(path, Config{Listen: "127.0.0.1:8765", Allow: []string{addr}}); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(3 * time.Second)
		for !slices.Equal(s.Get().Allow, []string{addr}) {
			if time.Now().After(deadline) {
				t.Fatalf("change to %s not seen", addr)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// An older bridge refuses unknown keys, so the key is written only when on.
func TestRemoteUpdateKeyIsWrittenOnlyWhenOn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	for _, on := range []bool{false, true} {
		c := Default()
		c.AllowRemoteUpdate = on
		if err := Save(path, c); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "allow_remote_update") != on {
			t.Errorf("on=%v:\n%s", on, b)
		}
		if got, err := Load(path); err != nil || got.AllowRemoteUpdate != on {
			t.Errorf("on=%v: read back %v, %v", on, got.AllowRemoteUpdate, err)
		}
	}
}
