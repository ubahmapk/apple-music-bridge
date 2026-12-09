package app

import (
	"context"
	"net"
	"strconv"
	"testing"

	"github.com/ubahmapk/apple-music-bridge/internal/config"
)

func portOf(t *testing.T, addr string) int {
	t.Helper()
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := strconv.Atoi(p)
	return n
}

func TestSetListenMovesARunningBridgeAndSaysSo(t *testing.T) {
	a1 := freeAddr(t)
	b, path, _ := start(t, a1)
	a2 := freeAddr(t)
	res, err := SetListen(context.Background(), path, "127.0.0.1", portOf(t, a2), false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Listen != a2 || !res.Changed || res.Bound != "true" {
		t.Fatalf("got %+v", res)
	}
	eventually(t, "the bridge to follow the file", func() bool { live, _, _ := b.Listening(); return live == a2 })
	if answers(a1) {
		t.Error("the old address still answers")
	}
	// Doing it again changes nothing and still reports the truth.
	res, err = SetListen(context.Background(), path, "127.0.0.1", portOf(t, a2), false)
	if err != nil || res.Changed || res.Bound != "true" {
		t.Fatalf("second call: %+v %v", res, err)
	}
}

func TestSetListenWithNoBridgeRunningJustSaves(t *testing.T) {
	path := t.TempDir() + "/config.toml"
	a1 := freeAddr(t)
	c := config.Default()
	c.Listen = a1
	if err := config.Save(path, c); err != nil {
		t.Fatal(err)
	}
	res, err := SetListen(context.Background(), path, "127.0.0.1", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Bound != "unknown" {
		t.Errorf("claimed %q with nothing running", res.Bound)
	}
	if got, _ := config.Load(path); got.Listen != "127.0.0.1:"+strconv.Itoa(portOf(t, a1)) {
		t.Errorf("port was not kept: %s", got.Listen)
	}
}

func TestSetListenRefusals(t *testing.T) {
	a1 := freeAddr(t)
	_, path, _ := start(t, a1)
	for _, ip := range []string{"0.0.0.0", "::", "224.0.0.1", "192.0.2.77", "localhost", "nonsense", ""} {
		if _, err := SetListen(context.Background(), path, ip, 0, true); err == nil {
			t.Errorf("%q accepted", ip)
		}
	}
	if _, err := SetListen(context.Background(), path, "127.0.0.1", 70000, true); err == nil {
		t.Error("bad port accepted")
	}
	if got, _ := config.Load(path); got.Listen != a1 {
		t.Errorf("a refusal changed the file to %s", got.Listen)
	}
}

// A network address needs --yes. Skipped on a machine with no network address.
func TestSetListenNetworkAddressNeedsConfirmation(t *testing.T) {
	cands := config.Candidates()
	if len(cands) == 0 {
		t.Skip("this machine has no network address")
	}
	a1 := freeAddr(t)
	_, path, _ := start(t, a1)
	if _, err := SetListen(context.Background(), path, cands[0].Addr.String(), 0, false); err == nil {
		t.Fatal("a network address was accepted without --yes")
	}
	if got, _ := config.Load(path); got.Listen != a1 {
		t.Errorf("the file changed to %s without confirmation", got.Listen)
	}
}
