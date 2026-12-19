// Package app wires the parts together, for both the terminal and the menu bar.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ubahmapk/apple-music-bridge/internal/config"
	"github.com/ubahmapk/apple-music-bridge/internal/music"
	"github.com/ubahmapk/apple-music-bridge/internal/server"
)

// Osascript is the system script runner.
const Osascript = "/usr/bin/osascript"

// retryEvery is how often a saved address that could not be bound is tried
// again. A variable so tests can shorten it.
var retryEvery = 10 * time.Second

// listenTCP opens a listener. A variable so tests can stand in for addresses
// this machine does not have.
var listenTCP = func(addr string) (net.Listener, error) {
	return (&net.ListenConfig{}).Listen(context.Background(), "tcp", addr)
}

// served is one listener with the HTTP server running on it. Closing the
// server, not just the listener, also ends connections it has already accepted,
// including event streams.
type served struct {
	addr string
	srv  *http.Server
}

// Bridge is a running instance.
type Bridge struct {
	Store  *config.Store
	Server *server.Server
	Path   string
	// Done receives the current server's error if it stops by itself, or nil
	// after a clean shutdown.
	Done chan error

	handler http.Handler
	listen  func(addr string) (net.Listener, error) // listenTCP as it was at start
	// busy counts deliberate changes in progress; reconcile stays out while it
	// is above zero. A counter, not a flag: with two changes waiting on b.mu, the
	// first to finish must not clear the second's mark, or the second one's own
	// save would call reconcile while holding b.mu.
	busy atomic.Int32

	mu      sync.Mutex
	cur     *served
	problem string // why the saved address is not the live one; empty when they match
	logged  string // the last problem written to the log, to avoid repeating it
	closed  bool
}

// Start serves until ctx ends. It fails at once on bad settings or when nothing
// can be bound.
func Start(ctx context.Context, path, version string) (*Bridge, error) {
	return StartWith(ctx, path, version, music.New(Osascript))
}

// StartWith is Start with the Music controller supplied.
func StartWith(ctx context.Context, path, version string, mus *music.Music) (*Bridge, error) {
	store, err := config.Open(path)
	if err != nil {
		return nil, err
	}
	saved := store.Get().Listen
	listen, every := listenTCP, retryEvery // read once: the goroutines below must not touch the variables
	live, problem, err := bindFirst(listen, saved)
	if err != nil {
		return nil, err
	}
	mus.SetFadeFile(filepath.Join(filepath.Dir(path), "fade-volume"))
	s := server.New(server.Options{Music: mus, Store: store, Listen: live.addr, Version: version})
	b := &Bridge{Store: store, Server: s, Path: path, Done: make(chan error, 1), handler: s.Handler(), listen: listen, problem: problem}
	b.mu.Lock()
	b.cur = b.serve(live.ln, live.addr)
	b.mu.Unlock()

	err = store.Watch(ctx, func(err error) {
		if err != nil {
			slog.Error("settings file ignored, keeping the last good settings", "err", err)
			return
		}
		c := store.Get()
		slog.Info("settings reloaded", "allow", c.Allow, "allow_control", c.AllowControl, "listen", c.Listen)
	})
	if err != nil {
		b.closeCurrent()
		return nil, err
	}
	store.OnChange(b.reconcile)
	go s.Poll(ctx)
	go mus.RestoreOnStart(ctx)
	go b.retry(ctx, every)
	go func() {
		<-ctx.Done()
		b.mu.Lock()
		b.closed = true
		cur := b.cur
		b.mu.Unlock()
		_ = cur.srv.Close()
		s.Close() //nolint:contextcheck // shutdown settles the volume on its own context: ctx has ended
	}()
	if problem != "" {
		slog.Error("listening on this Mac only", "saved", saved, "reason", problem)
	}
	slog.Info("listening", "address", live.addr)
	return b, nil
}

type opened struct {
	ln   net.Listener
	addr string
}

// bindFirst opens the saved address. If a network address cannot be bound, for
// example because DHCP gave this Mac another one, it serves on this Mac only
// instead, on the same port, and says why. Loopback that cannot be bound is an
// error: something else holds the port.
func bindFirst(listen func(string) (net.Listener, error), saved string) (opened, string, error) {
	ln, err := listen(saved)
	if err == nil {
		return opened{ln, saved}, "", nil
	}
	ap, perr := config.ParseListen(saved)
	if perr != nil || ap.Addr().IsLoopback() {
		return opened{}, "", err
	}
	fallback := netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), ap.Port()).String()
	ln2, err2 := listen(fallback)
	if err2 != nil {
		return opened{}, "", fmt.Errorf("%w (and %s is not available either: %w)", err, fallback, err2)
	}
	return opened{ln2, fallback}, fmt.Sprintf("cannot listen on %s: %v", saved, err), nil
}

// serve starts an HTTP server on ln and makes sure its stopping is handled.
func (b *Bridge) serve(ln net.Listener, addr string) *served {
	sv := &served{addr: addr, srv: &http.Server{Handler: b.handler, ReadHeaderTimeout: 5 * time.Second}}
	go func() {
		err := sv.srv.Serve(ln)
		b.mu.Lock()
		current := b.cur == sv
		b.mu.Unlock()
		if !current {
			return // replaced by a newer listener: not the app's end
		}
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		select {
		case b.Done <- err:
		default:
		}
	}()
	return sv
}

func (b *Bridge) closeCurrent() {
	b.mu.Lock()
	cur := b.cur
	b.mu.Unlock()
	if cur != nil {
		_ = cur.srv.Close()
	}
}

// Listening reports the address being served, the saved one, and why they
// differ (empty when they do not).
func (b *Bridge) Listening() (live, saved, problem string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cur.addr, b.Store.Get().Listen, b.problem
}

// swapLocked puts ln into service and retires the old server. b.mu is held.
func (b *Bridge) swapLocked(ln net.Listener, addr string) {
	old := b.cur
	b.Server.SetListen(addr)
	b.cur = b.serve(ln, addr)
	b.problem, b.logged = "", ""
	_ = old.srv.Close() // ends its open connections too
	slog.Info("listening", "address", addr, "was", old.addr)
}

// ChangeListen moves the bridge to addr and saves it, in that order: the file
// is only written once the new address is really bound. addr must be an address
// of this Mac. Calls are serialised.
func (b *Bridge) ChangeListen(addr string) error {
	ap, err := config.CheckLocal(addr)
	if err != nil {
		return err
	}
	addr = ap.String()
	b.busy.Add(1)
	defer b.busy.Add(-1)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return errors.New("the bridge is stopping")
	}
	if addr == b.cur.addr && b.Store.Get().Listen == addr {
		return nil
	}
	var ln net.Listener
	if addr != b.cur.addr {
		if ln, err = b.listen(addr); err != nil {
			return err
		}
	}
	if err := b.Store.Update(func(c *config.Config) { c.Listen = addr }); err != nil {
		if ln != nil {
			_ = ln.Close()
		}
		return err
	}
	if ln != nil {
		b.swapLocked(ln, addr)
	} else {
		b.problem, b.logged = "", ""
	}
	return nil
}

// reconcile follows the saved address after any change to the settings: from
// the file, the command line, or another part of this program. A failure keeps
// what is live, records why, and is tried again by retry.
func (b *Bridge) reconcile() {
	if b.busy.Load() > 0 || b.Store.Err() != nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	// Read under the lock: a choice made just before this call took the lock
	// must not be undone by a value read just before it.
	want := b.Store.Get().Listen
	if want == b.cur.addr {
		b.problem, b.logged = "", ""
		return
	}
	ln, err := b.listen(want)
	if err != nil {
		b.problem = fmt.Sprintf("cannot listen on %s: %v", want, err)
		if b.logged != b.problem {
			b.logged = b.problem
			slog.Error("listening on "+b.cur.addr+" instead", "saved", want, "reason", err)
		}
		return
	}
	b.swapLocked(ln, want)
}

// checkLive moves the bridge to this Mac only when the address it serves on has
// left this Mac (a new DHCP address, a cable pulled). Such a listener keeps
// "serving" a dead address and the saved address still matches it, so nothing
// else would notice. reconcile, called next, reports why the saved one cannot be used.
func (b *Bridge) checkLive() {
	if b.busy.Load() > 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	ap, err := config.ParseListen(b.cur.addr)
	if err != nil || config.IsLocal(ap.Addr()) {
		return
	}
	fallback := fmt.Sprintf("127.0.0.1:%d", ap.Port())
	ln, err := b.listen(fallback)
	if err != nil {
		b.problem = fmt.Sprintf("%s is no longer an address of this Mac, and this Mac only could not be used: %v", ap.Addr(), err)
		return
	}
	slog.Warn("the address being served has left this Mac", "address", b.cur.addr)
	b.swapLocked(ln, fallback)
}

// retry tries the saved address again while it differs from the live one.
func (b *Bridge) retry(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			b.checkLive()
			b.reconcile()
		}
	}
}

// Check is one line of the setup report.
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// Doctor checks the setup without changing anything. Set running when called
// from inside the bridge, which already holds the port.
func Doctor(ctx context.Context, path string, running bool) []Check {
	checks := []Check{}
	add := func(name string, err error, detail string) {
		c := Check{Name: name, OK: err == nil, Detail: detail}
		if err != nil {
			c.Detail = err.Error()
		}
		checks = append(checks, c)
	}
	c, err := config.Load(path)
	add("settings", err, "settings file is readable")
	_, err = music.New(Osascript).Status(ctx)
	add("music", err, "Music answered")
	if ap, perr := config.ParseListen(c.Listen); perr == nil && !config.IsLocal(ap.Addr()) {
		add("address", fmt.Errorf("%s is not an address of this Mac now; the bridge serves on this Mac only until it is", ap.Addr()), "")
	}
	if !running {
		ln, err := listenTCP(c.Listen)
		if err == nil {
			_ = ln.Close()
		}
		add("port", err, c.Listen+" is free (the bridge is not running)")
	}
	switch {
	case len(c.Allow) == 0:
		add("companion", nil, "no address allowed yet; only this Mac can connect")
	default:
		add("companion", nil, "allowed: "+strings.Join(c.Allow, ", "))
	}
	return checks
}

// Report renders checks as plain text for a dialog.
func Report(checks []Check) string {
	var b strings.Builder
	for _, c := range checks {
		mark := "OK"
		if !c.OK {
			mark = "PROBLEM"
		}
		fmt.Fprintf(&b, "%s  %s: %s\n", mark, c.Name, c.Detail)
	}
	return b.String()
}
