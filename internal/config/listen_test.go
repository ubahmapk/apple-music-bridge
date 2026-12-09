package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

// withOwn makes this test see a fixed set of own addresses.
func withOwn(t *testing.T, addrs ...string) {
	t.Helper()
	old := ownAddrs
	ownAddrs = func() []netip.Addr {
		var out []netip.Addr
		for _, a := range addrs {
			out = append(out, netip.MustParseAddr(a))
		}
		return out
	}
	t.Cleanup(func() { ownAddrs = old })
}

func TestParseListen(t *testing.T) {
	for in, want := range map[string]string{
		"127.0.0.1:8765":        "127.0.0.1:8765",
		" 192.0.2.5:9000 ":      "192.0.2.5:9000",
		"[::1]:8765":            "[::1]:8765",
		"[::ffff:192.0.2.5]:80": "192.0.2.5:80",
	} {
		got, err := ParseListen(in)
		if err != nil || got.String() != want {
			t.Errorf("%q: got %v err %v, want %s", in, got, err, want)
		}
	}
	for _, bad := range []string{
		"0.0.0.0:8765", "[::]:8765", "224.0.0.1:8765", "255.255.255.255:8765",
		"[fe80::1%en0]:8765", "localhost:8765", "example.local:8765", "192.0.2.5",
		"192.0.2.5:0", "192.0.2.5:99999", ":8765", "", "192.0.2.0/24:8765",
	} {
		if _, err := ParseListen(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestIsLocalAndCheckLocal(t *testing.T) {
	withOwn(t, "192.0.2.5", "fe80::1")
	for addr, want := range map[string]bool{
		"127.0.0.1": true, "::1": true, "192.0.2.5": true, "::ffff:192.0.2.5": true,
		"192.0.2.6": false, "2001:db8::1": false,
	} {
		if got := IsLocal(netip.MustParseAddr(addr)); got != want {
			t.Errorf("IsLocal(%s) = %v", addr, got)
		}
	}
	if _, err := CheckLocal("192.0.2.5:8765"); err != nil {
		t.Errorf("own address refused: %v", err)
	}
	if _, err := CheckLocal("192.0.2.6:8765"); err == nil {
		t.Error("an address of another machine was accepted")
	}
	if _, err := CheckLocal("0.0.0.0:8765"); err == nil {
		t.Error("0.0.0.0 accepted")
	}
}

// A saved address that has gone away must not stop the settings from loading,
// or the menu could not repair it.
func TestLoadAcceptsAddressNotOnThisMac(t *testing.T) {
	withOwn(t, "192.0.2.5")
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("listen = '192.0.2.99:8765'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil || c.Listen != "192.0.2.99:8765" {
		t.Fatalf("got %+v err %v", c, err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(c *Config) { c.AllowControl = false }); err != nil {
		t.Errorf("settings cannot be changed while the address is missing: %v", err)
	}
}

func TestLoadRefusesUnsafeListen(t *testing.T) {
	for _, bad := range []string{"0.0.0.0:8765", "[::]:8765", "localhost:8765", "192.0.2.5", "192.0.2.5:0"} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte("listen = '"+bad+"'\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Errorf("%q loaded", bad)
		}
	}
}

func TestAllowsOwnAddresses(t *testing.T) {
	withOwn(t, "192.0.2.5")
	c := Default() // allow list empty
	for addr, want := range map[string]bool{
		"127.0.0.1": true, "192.0.2.5": true, "::ffff:192.0.2.5": true,
		"192.0.2.6": false, "198.51.100.1": false,
	} {
		if got := c.Allows(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s: got %v", addr, got)
		}
	}
	c.Allow = []string{"192.0.2.6"}
	if !c.Allows(netip.MustParseAddr("192.0.2.6")) {
		t.Error("listed address refused")
	}
}

func TestCandidates(t *testing.T) {
	old := candidates
	candidates = func() []Iface { return []Iface{{"en0", netip.MustParseAddr("192.0.2.5")}} }
	t.Cleanup(func() { candidates = old })
	if got := Candidates(); len(got) != 1 || got[0].Name != "en0" {
		t.Fatalf("got %v", got)
	}
	// The real lookup never offers loopback, link-local, or non-IPv4 addresses.
	candidates = old
	for _, c := range Candidates() {
		a := c.Addr
		if !a.Is4() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsUnspecified() || a.IsMulticast() {
			t.Errorf("offered %v on %s", a, c.Name)
		}
	}
}
