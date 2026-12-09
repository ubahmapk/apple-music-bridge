package config

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
)

// ParseListen checks the syntax of a listen address: one IP address and a port,
// nothing that could mean more than one machine. It does not check that the
// address is on this Mac (see IsLocal): a saved address that has gone away, for
// example after a DHCP change, must not stop the settings from loading, or the
// menu could not be used to repair it.
func ParseListen(s string) (netip.AddrPort, error) {
	s = strings.TrimSpace(s)
	ap, err := netip.ParseAddrPort(s)
	if err != nil {
		return netip.AddrPort{}, fmt.Errorf("%q is not an IP address and port such as 192.0.2.5:8765", s)
	}
	a, err := ParseAddr(ap.Addr().String())
	if err != nil {
		return netip.AddrPort{}, err
	}
	if ap.Port() == 0 {
		return netip.AddrPort{}, fmt.Errorf("%q: the port must be between 1 and 65535", s)
	}
	return netip.AddrPortFrom(a, ap.Port()), nil
}

// ownAddrs lists this Mac's interface addresses. A variable so tests can
// replace it.
var ownAddrs = func() []netip.Addr {
	list, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, a := range list {
		if prefix, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, prefix.Addr().Unmap().WithZone(""))
		}
	}
	return out
}

// IsLocal reports whether an address belongs to this Mac: loopback or one of
// its interface addresses. Read live, so an address change needs no restart.
func IsLocal(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	if a.IsLoopback() {
		return true
	}
	// A link-local IPv6 address is only meaningful on one link, and the zone is
	// dropped for comparing, so another device could present a copy of ours on a
	// different link and pass. Never treat one as this Mac.
	if a.Is6() && a.IsLinkLocalUnicast() {
		return false
	}
	return slices.Contains(own(), a)
}

// own reads ownAddrs under a lock, because UseOwnAddrs can swap it while the
// bridge's goroutines are running.
func own() []netip.Addr {
	ownMu.RLock()
	f := ownAddrs
	ownMu.RUnlock()
	return f()
}

var ownMu sync.RWMutex

// UseOwnAddrs replaces the list of this Mac's addresses and returns a function
// that puts the real one back. For tests in other packages.
func UseOwnAddrs(f func() []netip.Addr) (restore func()) {
	ownMu.Lock()
	old := ownAddrs
	ownAddrs = f
	ownMu.Unlock()
	return func() {
		ownMu.Lock()
		ownAddrs = old
		ownMu.Unlock()
	}
}

// CheckLocal is ParseListen plus a check that the address is on this Mac. Use it
// when someone chooses an address, never when loading the saved one.
func CheckLocal(s string) (netip.AddrPort, error) {
	ap, err := ParseListen(s)
	if err != nil {
		return ap, err
	}
	if !IsLocal(ap.Addr()) {
		return ap, fmt.Errorf("%s is not an address of this Mac", ap.Addr())
	}
	return ap, nil
}

// Iface is one network address of this Mac that Companion could use.
type Iface struct {
	Name string
	Addr netip.Addr
}

// candidates lists the interfaces to offer. A variable so tests can replace it.
var candidates = func() []Iface {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []Iface
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			prefix, err := netip.ParsePrefix(a.String())
			if err != nil {
				continue
			}
			ip := prefix.Addr().Unmap()
			if ip.Is4() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified() && !ip.IsMulticast() {
				out = append(out, Iface{Name: ifc.Name, Addr: ip})
			}
		}
	}
	return out
}

// Candidates lists this Mac's usable IPv4 addresses, without loopback and
// link-local ones.
func Candidates() []Iface { return candidates() }
