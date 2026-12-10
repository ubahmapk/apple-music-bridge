package app

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/ubahmapk/apple-music-bridge/internal/config"
	"github.com/ubahmapk/apple-music-bridge/internal/server"
)

// ListenResult is what the listen command prints. Bound says whether a running
// bridge answered on the new address: "true", "false", or "unknown" when no
// bridge was running to ask.
type ListenResult struct {
	Listen  string `json:"listen"`
	Changed bool   `json:"changed"`
	Bound   string `json:"bound"`
}

// probe asks a bridge for its info, the way Companion does.
func probe(ctx context.Context, addr string) bool {
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/v1/info", nil)
	if err != nil {
		return false
	}
	req.Header.Set(server.Header, "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// SetListen writes a new listen address into the settings. A running bridge
// moves to it by itself; this then checks that it did. ip must be an address of
// this Mac. Anything other than this Mac only needs yes, because it lets other
// computers on the network reach the bridge. port 0 keeps the current port.
func SetListen(ctx context.Context, path, ip string, port int, yes bool) (ListenResult, error) {
	store, err := config.Open(path)
	if err != nil {
		return ListenResult{}, err
	}
	current := store.Get().Listen
	if port == 0 {
		cur, err := config.ParseListen(current)
		if err != nil {
			return ListenResult{}, err
		}
		port = int(cur.Port())
	}
	ap, err := config.CheckLocal(net.JoinHostPort(ip, strconv.Itoa(port)))
	if err != nil {
		return ListenResult{}, err
	}
	target := ap.String()
	if !ap.Addr().IsLoopback() && !yes {
		return ListenResult{}, errors.New("this lets other computers on the network reach the bridge, " +
			"and only addresses in the Companion list can send commands; run it again with --yes to confirm")
	}
	running := probe(ctx, current)
	res := ListenResult{Listen: target, Changed: target != current, Bound: "unknown"}
	if res.Changed {
		if err := store.Update(func(c *config.Config) { c.Listen = target }); err != nil {
			return ListenResult{}, err
		}
	}
	if !running {
		return res, nil
	}
	res.Bound = "false"
	deadline := time.Now().Add(2 * time.Second)
	for {
		if probe(ctx, target) {
			res.Bound = "true"
			return res, nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return res, nil //nolint:nilerr // an address that did not answer is reported as Bound "false", not as a failure
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// loopback is this Mac's own address, for the --this-mac-only form.
var loopback = netip.AddrFrom4([4]byte{127, 0, 0, 1})

// ThisMacOnly is the address the listen command uses for --this-mac-only.
func ThisMacOnly() string { return loopback.String() }
