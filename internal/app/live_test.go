package app

import (
	"context"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"

	"github.com/ubahmapk/apple-music-bridge/internal/config"
)

// If the address being served leaves this Mac (a new DHCP address), the bridge
// moves to this Mac only and says why, instead of looking healthy on a dead address.
func TestLiveAddressLeavingThisMacFallsBack(t *testing.T) {
	_, port, _ := net.SplitHostPort(freeAddr(t))
	netAddr := "192.0.2.1:" + port
	var present atomic.Bool
	present.Store(true)
	old := listenTCP
	listenTCP = func(addr string) (net.Listener, error) {
		if addr == netAddr {
			if !present.Load() {
				return nil, &net.OpError{Op: "listen", Err: net.ErrClosed}
			}
			return (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0") // stands in for the network address
		}
		return (&net.ListenConfig{}).Listen(context.Background(), "tcp", addr)
	}
	t.Cleanup(func() { listenTCP = old })
	restore := config.UseOwnAddrs(func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("192.0.2.1")} })
	t.Cleanup(restore)

	b, _, _ := start(t, netAddr)
	if live, _, p := b.Listening(); live != netAddr || p != "" {
		t.Fatalf("Listening() = %q %q", live, p)
	}

	// The address goes away: no longer on this Mac, and cannot be bound.
	present.Store(false)
	restore2 := config.UseOwnAddrs(func() []netip.Addr { return nil })
	t.Cleanup(restore2)
	eventually(t, "the bridge to move to this Mac only", func() bool {
		live, _, p := b.Listening()
		return live == "127.0.0.1:"+port && p != "" && answers(live)
	})
	notDone(t, b)
}
