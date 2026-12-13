// Package config reads, writes and watches the bridge settings file.
package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/fsnotify/fsnotify"
	"github.com/pelletier/go-toml/v2"
)

// Config is the content of config.toml.
type Config struct {
	// Listen is the one IP address and port the bridge serves on. A running
	// bridge moves to a changed address at once.
	Listen string `toml:"listen"`
	// Allow lists the Companion addresses. This Mac itself (loopback and its own
	// addresses) is always allowed.
	Allow []string `toml:"allow"`
	// AllowControl false rejects every command; state is still reported.
	AllowControl bool `toml:"allow_control"`
	// AllowRemoteUpdate lets Companion install a newer release. The menu sets
	// it; nothing on the network can. It is written only when on, because an
	// older bridge refuses a settings file with a key it does not know.
	AllowRemoteUpdate bool `toml:"allow_remote_update,omitempty"`
	// Hosts lists extra DNS names that Companion may use to reach this Mac.
	// This Mac's own name, localhost and its own IP addresses always work.
	Hosts []string `toml:"hosts"`
}

// Default listens on this Mac only and allows nobody else.
func Default() Config {
	return Config{Listen: "127.0.0.1:8765", Allow: []string{}, AllowControl: true, Hosts: []string{}}
}

var hostName = regexp.MustCompile(`^[a-z0-9]([a-z0-9_-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9_-]*[a-z0-9])?)*$`)

// ParseHosts checks a list of DNS names, lower-cases them and drops repeats.
// A name is a plain host name: no port, no wildcard, and not an IP address
// (this Mac's own addresses are always accepted already).
func ParseHosts(in []string) ([]string, error) {
	out := []string{}
	for _, raw := range in {
		h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
		if _, err := netip.ParseAddr(h); err == nil {
			return nil, fmt.Errorf("%q is an IP address; only DNS names go here", raw)
		}
		if len(h) > 253 || !hostName.MatchString(h) {
			return nil, fmt.Errorf("%q is not a plain host name (no port, wildcard or spaces)", raw)
		}
		if !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out, nil
}

// Allows reports whether a peer may talk to the bridge. This Mac counts as
// allowed under any of its own addresses: when the bridge listens on a network
// address, a program on this Mac that connects to it arrives from that address,
// and only this machine can complete a connection from its own address.
func (c Config) Allows(peer netip.Addr) bool {
	peer = peer.Unmap().WithZone("")
	return peer.IsLoopback() || slices.Contains(c.Allow, peer.String()) || IsLocal(peer)
}

// DefaultPath is where the settings live unless --config says otherwise.
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "apple-music-bridge", "config.toml"), nil
}

// ParseAddr accepts one host address. Anything that could mean more than one
// machine is refused.
func ParseAddr(s string) (netip.Addr, error) {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		return netip.Addr{}, fmt.Errorf("%q is not a single IP address", strings.TrimSpace(s))
	}
	if a.Zone() != "" {
		return netip.Addr{}, fmt.Errorf("%s: zone ids are not supported", a)
	}
	a = a.Unmap()
	if a.IsUnspecified() || a.IsMulticast() || a == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return netip.Addr{}, fmt.Errorf("%s does not name one machine", a)
	}
	return a, nil
}

// ParseList reads a comma-separated list of addresses. An empty string is an
// empty list.
func ParseList(s string) ([]string, error) {
	out := []string{}
	for _, part := range strings.Split(s, ",") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		a, err := ParseAddr(part)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, a.String()) {
			out = append(out, a.String())
		}
	}
	return out, nil
}

// Load reads the file. A missing file gives the defaults; a bad one is an error.
func Load(path string) (Config, error) {
	c := Default()
	data, err := os.ReadFile(path) //nolint:gosec // the settings path is chosen by the person running the program
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields() // a misspelled key must not be silently ignored
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	ap, err := ParseListen(c.Listen)
	if err != nil {
		return c, fmt.Errorf("listen: %w", err)
	}
	c.Listen = ap.String()
	if c.Allow, err = ParseList(strings.Join(c.Allow, ",")); err != nil {
		return c, fmt.Errorf("allow: %w", err)
	}
	if c.Hosts, err = ParseHosts(c.Hosts); err != nil {
		return c, fmt.Errorf("hosts: %w", err)
	}
	return c, nil
}

// Save replaces the file in one step, readable by this user only.
func Save(path string, c Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := toml.Marshal(c)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // gone already after a successful rename
	_, werr := tmp.Write(data)
	if err := errors.Join(tmp.Chmod(0o600), werr, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Store holds the last good settings of a running bridge.
type Store struct {
	path string

	mu       sync.Mutex
	current  Config
	err      error
	onChange []func()
}

// Open loads the file. It fails on a bad file rather than guessing.
func Open(path string) (*Store, error) {
	c, err := Load(path)
	if err != nil {
		return nil, err
	}
	return &Store{path: path, current: c}, nil
}

// Get returns the settings in force.
func (s *Store) Get() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.current
	c.Allow = slices.Clone(c.Allow)
	c.Hosts = slices.Clone(c.Hosts)
	return c
}

// Err is the reason the file on disk is currently being ignored, if it is.
func (s *Store) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// OnChange registers a callback for every reload, good or bad.
func (s *Store) OnChange(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onChange = append(s.onChange, f)
}

// Reload reads the file again, keeping the last good settings if it is bad.
func (s *Store) Reload() error {
	c, err := Load(s.path)
	s.mu.Lock()
	s.err = err
	if err == nil {
		s.current = c
	}
	callbacks := slices.Clone(s.onChange)
	s.mu.Unlock()
	for _, f := range callbacks {
		f()
	}
	return err
}

// Update edits the file as it is on disk now, then applies it.
func (s *Store) Update(edit func(*Config)) error {
	c, err := Load(s.path)
	if err != nil {
		return err // never overwrite a file we cannot read
	}
	edit(&c)
	if err := Save(s.path, c); err != nil {
		return err
	}
	return s.Reload()
}

// Watch reloads when the file changes. It watches the directory, because
// atomic writes replace the file.
func (s *Store) Watch(ctx context.Context, report func(error)) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	if err := w.Add(filepath.Dir(s.path)); err != nil {
		_ = w.Close()
		return err
	}
	go func() {
		defer func() { _ = w.Close() }()
		for {
			select {
			case <-ctx.Done():
				return
			case e, ok := <-w.Events:
				if !ok {
					return
				}
				if filepath.Clean(e.Name) == filepath.Clean(s.path) {
					report(s.Reload())
				}
			case err, ok := <-w.Errors:
				if !ok {
					return
				}
				report(err)
			}
		}
	}()
	return nil
}
