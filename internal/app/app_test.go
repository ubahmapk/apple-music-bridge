package app

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ubahmapk/apple-music-bridge/internal/config"
	"github.com/ubahmapk/apple-music-bridge/internal/music"
	"github.com/ubahmapk/apple-music-bridge/internal/server"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

// start runs a bridge on listen with a Music controller that always fails, so
// no real Music is touched.
func start(t *testing.T, listen string) (*Bridge, string, context.CancelFunc) {
	t.Helper()
	old := retryEvery
	retryEvery = 50 * time.Millisecond
	t.Cleanup(func() { retryEvery = old })
	path := filepath.Join(t.TempDir(), "config.toml")
	c := config.Default()
	c.Listen = listen
	if err := config.Save(path, c); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b, err := StartWith(ctx, path, "test", music.New("/usr/bin/false"))
	if err != nil {
		t.Fatal(err)
	}
	return b, path, cancel
}

func request(addr, path string) (*http.Response, error) {
	req, _ := http.NewRequestWithContext(context.Background(), "GET", "http://"+addr+path, nil)
	req.Header.Set(server.Header, "1")
	return (&http.Client{Timeout: 3 * time.Second}).Do(req)
}

func answers(addr string) bool {
	resp, err := request(addr, "/v1/info")
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode == 200
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func savedListen(t *testing.T, path string) string {
	t.Helper()
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return c.Listen
}

func notDone(t *testing.T, b *Bridge) {
	t.Helper()
	select {
	case err := <-b.Done:
		t.Fatalf("the bridge stopped (%v)", err)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestChangeListenMovesAndClosesOldConnections(t *testing.T) {
	a1 := freeAddr(t)
	b, path, _ := start(t, a1)
	if !answers(a1) {
		t.Fatal("not answering at the start")
	}
	stream, err := request(a1, "/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Body.Close() }()
	ended := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, stream.Body); close(ended) }()

	a2 := freeAddr(t)
	if err := b.ChangeListen(a2); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		t.Fatal("the open event stream survived the move")
	}
	if answers(a1) {
		t.Error("the old address still answers")
	}
	if !answers(a2) {
		t.Error("the new address does not answer (Host check not following the port?)")
	}
	if live, saved, problem := b.Listening(); live != a2 || saved != a2 || problem != "" {
		t.Errorf("Listening() = %q %q %q", live, saved, problem)
	}
	if got := savedListen(t, path); got != a2 {
		t.Errorf("file says %s", got)
	}
	if got := b.Server.Snapshot().Listen; got != a2 {
		t.Errorf("menu would copy %s", got)
	}
	notDone(t, b) // moving must not end the app
}

func TestChangeListenBusyPortChangesNothing(t *testing.T) {
	a1 := freeAddr(t)
	b, path, _ := start(t, a1)
	hold, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Close() }()
	if err := b.ChangeListen(hold.Addr().String()); err == nil {
		t.Fatal("moved onto a busy port")
	}
	if !answers(a1) {
		t.Error("the old address stopped answering")
	}
	if got := savedListen(t, path); got != a1 {
		t.Errorf("file changed to %s", got)
	}
	notDone(t, b)
}

func TestChangeListenRefusesWhatIsNotThisMac(t *testing.T) {
	a1 := freeAddr(t)
	b, path, _ := start(t, a1)
	for _, bad := range []string{"0.0.0.0:8765", "192.0.2.77:8765", "localhost:8765", "127.0.0.1:0"} {
		if err := b.ChangeListen(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if savedListen(t, path) != a1 || !answers(a1) {
		t.Error("a refused change had an effect")
	}
}

func TestChangeListenSameAddressIsANoOp(t *testing.T) {
	a1 := freeAddr(t)
	b, _, _ := start(t, a1)
	if err := b.ChangeListen(a1); err != nil {
		t.Fatal(err)
	}
	if !answers(a1) {
		t.Error("stopped answering")
	}
	notDone(t, b)
}

func TestChangeListenCalledTogether(t *testing.T) {
	b, path, _ := start(t, freeAddr(t))
	targets := []string{freeAddr(t), freeAddr(t), freeAddr(t), freeAddr(t)}
	var wg sync.WaitGroup
	for _, a := range targets {
		wg.Add(1)
		go func() { defer wg.Done(); _ = b.ChangeListen(a) }()
	}
	wg.Wait()
	live, saved, problem := b.Listening()
	if live != saved || problem != "" || savedListen(t, path) != live || !answers(live) {
		t.Errorf("disagree after concurrent moves: live %s saved %s problem %q file %s", live, saved, problem, savedListen(t, path))
	}
	notDone(t, b)
}

func TestFileEditMovesTheBridgeAndABusyPortIsRetried(t *testing.T) {
	a1 := freeAddr(t)
	b, path, _ := start(t, a1)

	// An edit to a free address is followed.
	a2 := freeAddr(t)
	c := config.Default()
	c.Listen = a2
	if err := config.Save(path, c); err != nil {
		t.Fatal(err)
	}
	_ = b.Store.Reload()
	eventually(t, "move to the edited address", func() bool { live, _, _ := b.Listening(); return live == a2 && answers(a2) })

	// An edit to a busy address keeps the old one, says why, and binds it once free.
	hold, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	busy := hold.Addr().String()
	c.Listen = busy
	if err := config.Save(path, c); err != nil {
		t.Fatal(err)
	}
	_ = b.Store.Reload()
	eventually(t, "the problem to be recorded", func() bool { _, _, p := b.Listening(); return p != "" })
	if live, saved, _ := b.Listening(); live != a2 || saved != busy || !answers(a2) {
		t.Errorf("live %s saved %s", live, saved)
	}
	_ = hold.Close()
	eventually(t, "the retry to bind the saved address", func() bool {
		live, _, p := b.Listening()
		return live == busy && p == "" && answers(busy)
	})
	notDone(t, b)
}

func TestFallsBackToThisMacAndRetries(t *testing.T) {
	missing := "192.0.2.1:" + func() string { _, p, _ := net.SplitHostPort(freeAddr(t)); return p }()
	var appeared atomic.Bool
	old := listenTCP
	listenTCP = func(addr string) (net.Listener, error) {
		if addr == missing {
			if !appeared.Load() {
				return nil, errors.New("can't assign requested address")
			}
			return (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0") // stands in for the returned address
		}
		return (&net.ListenConfig{}).Listen(context.Background(), "tcp", addr)
	}
	t.Cleanup(func() { listenTCP = old })

	b, path, _ := start(t, missing)
	live, saved, problem := b.Listening()
	_, port, _ := net.SplitHostPort(missing)
	if live != "127.0.0.1:"+port || saved != missing || problem == "" {
		t.Fatalf("Listening() = %q %q %q", live, saved, problem)
	}
	if !answers(live) {
		t.Error("not serving on this Mac")
	}
	if got := savedListen(t, path); got != missing {
		t.Errorf("the saved address was rewritten to %s", got)
	}

	// Menu and settings still work while the address is missing.
	if err := b.Store.Update(func(c *config.Config) { c.AllowControl = false }); err != nil {
		t.Errorf("settings locked while the address is missing: %v", err)
	}

	appeared.Store(true)
	eventually(t, "the saved address to be bound", func() bool { l, _, p := b.Listening(); return l == missing && p == "" })
	if answers(live) {
		t.Error("the fallback address is still open after the real one came back")
	}
	notDone(t, b)
}

func TestStartFailsWhenLoopbackIsBusy(t *testing.T) {
	hold, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Close() }()
	path := filepath.Join(t.TempDir(), "config.toml")
	c := config.Default()
	c.Listen = hold.Addr().String()
	if err := config.Save(path, c); err != nil {
		t.Fatal(err)
	}
	if _, err := StartWith(context.Background(), path, "test", music.New("/usr/bin/false")); err == nil {
		t.Fatal("started on a busy port")
	}

	// A missing network address whose loopback fallback is also busy is an error too.
	_, port, _ := net.SplitHostPort(hold.Addr().String())
	c.Listen = "192.0.2.1:" + port
	if err := config.Save(path, c); err != nil {
		t.Fatal(err)
	}
	if _, err := StartWith(context.Background(), path, "test", music.New("/usr/bin/false")); err == nil {
		t.Fatal("started with nothing to serve on")
	}
}

func TestShutdownReportsNilAndNotAnError(t *testing.T) {
	b, _, cancel := start(t, freeAddr(t))
	cancel()
	select {
	case err := <-b.Done:
		if err != nil {
			t.Errorf("clean shutdown reported %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Done never fired")
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); _ = b.ChangeListen(freeAddr(t)) }()
	wg.Wait() // must return, not hang or panic, after shutdown
}
