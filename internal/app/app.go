// Package app wires the parts together, for both the terminal and the menu bar.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/ubahmapk/apple-music-bridge/internal/config"
	"github.com/ubahmapk/apple-music-bridge/internal/music"
	"github.com/ubahmapk/apple-music-bridge/internal/server"
)

// Osascript is the system script runner.
const Osascript = "/usr/bin/osascript"

// Bridge is a running instance.
type Bridge struct {
	Store  *config.Store
	Server *server.Server
	Path   string
	// Done receives the server's error if it stops by itself.
	Done chan error
}

// Start serves until ctx ends. It fails at once on bad settings or a busy port.
func Start(ctx context.Context, path, version string) (*Bridge, error) {
	store, err := config.Open(path)
	if err != nil {
		return nil, err
	}
	listen := store.Get().Listen
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return nil, err
	}
	s := server.New(server.Options{Music: music.New(Osascript), Store: store, Listen: listen, Version: version})
	err = store.Watch(ctx, func(err error) {
		if err != nil {
			slog.Error("settings file ignored, keeping the last good settings", "err", err)
			return
		}
		c := store.Get()
		slog.Info("settings reloaded", "allow", c.Allow, "allow_control", c.AllowControl)
	})
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	go s.Poll(ctx)
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	b := &Bridge{Store: store, Server: s, Path: path, Done: make(chan error, 1)}
	go func() {
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			b.Done <- err
			return
		}
		b.Done <- nil
	}()
	slog.Info("listening", "address", listen)
	return b, nil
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
	if !running {
		ln, err := net.Listen("tcp", c.Listen)
		if err == nil {
			_ = ln.Close()
		}
		add("port", err, c.Listen+" is free (the bridge is not running)")
	}
	if len(c.Allow) == 0 {
		add("companion", nil, "no address allowed yet; only this Mac can connect")
	} else {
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
