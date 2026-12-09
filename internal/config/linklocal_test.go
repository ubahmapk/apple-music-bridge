package config

import (
	"net/netip"
	"testing"
)

// A device on another link can present a copy of this Mac's link-local IPv6
// address. Zones are dropped when comparing, so it would match; such an address
// must never count as this Mac.
func TestLinkLocalIPv6IsNeverThisMac(t *testing.T) {
	withOwn(t, "192.0.2.5", "fe80::1", "2001:db8::10")
	for _, s := range []string{"fe80::1", "fe80::1%en1", "fe80::abcd"} {
		a := netip.MustParseAddr(s)
		if IsLocal(a) {
			t.Errorf("IsLocal(%s) is true", s)
		}
		if (Config{}).Allows(a) {
			t.Errorf("Allows(%s) is true with an empty allow list", s)
		}
	}
	if _, err := CheckLocal("[fe80::1]:8765"); err == nil {
		t.Error("a link-local address was accepted as a listen address")
	}
	// The rest still works: an ordinary own address is this Mac.
	if !(Config{}).Allows(netip.MustParseAddr("192.0.2.5")) || !(Config{}).Allows(netip.MustParseAddr("2001:db8::10")) {
		t.Error("an ordinary own address was refused")
	}
}
