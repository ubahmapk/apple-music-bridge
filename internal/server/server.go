// Package server is the network face of the bridge: commands and queries over
// HTTP, live state over server-sent events.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/ubahmapk/apple-music-bridge/internal/config"
	"github.com/ubahmapk/apple-music-bridge/internal/music"
)

// Health says whether Music can be reached and whether commands are accepted.
type Health struct {
	OK      bool `json:"ok"`
	Control bool `json:"control"`
	*music.Error
}

// Snapshot is what a local user interface shows.
type Snapshot struct {
	Listen      string
	Streams     int
	Health      Health
	State       *music.State
	LastRefused string
}

type event struct {
	name string
	data any
}

type stream struct {
	events chan event
	done   chan struct{}
	once   sync.Once
}

func (st *stream) close() { st.once.Do(func() { close(st.done) }) }

// Options configure a Server.
type Options struct {
	Music     *music.Music
	Store     *config.Store
	Listen    string
	Version   string
	Heartbeat time.Duration
	Log       *slog.Logger
}

// Server holds the latest state and the connected event streams.
type Server struct {
	music     *music.Music
	store     *config.Store
	listen    string
	version   string
	heartbeat time.Duration
	log       *slog.Logger
	wake      chan struct{}

	mu        sync.Mutex
	streams   map[netip.Addr]*stream
	state     *music.State
	seenAt    time.Time
	health    Health
	refused   string
	playlists json.RawMessage
}

// New builds a Server and follows changes to the settings.
func New(o Options) *Server {
	if o.Heartbeat == 0 {
		o.Heartbeat = 2 * time.Second
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	s := &Server{
		music: o.Music, store: o.Store, listen: o.Listen, version: o.Version,
		heartbeat: o.Heartbeat, log: o.Log,
		wake: make(chan struct{}, 1), streams: map[netip.Addr]*stream{},
		health: Health{Control: o.Store.Get().AllowControl},
	}
	o.Store.OnChange(s.applyConfig)
	return s
}

// applyConfig drops streams that are no longer allowed and reports a change to
// the control switch.
func (s *Server) applyConfig() {
	c := s.store.Get()
	s.mu.Lock()
	defer s.mu.Unlock()
	for addr, st := range s.streams {
		if !c.Allows(addr) {
			st.close()
			delete(s.streams, addr)
		}
	}
	if s.health.Control != c.AllowControl {
		s.health.Control = c.AllowControl
		s.send(event{"health", s.health})
	}
}

// current is the stored state with the position brought up to now. The stored
// baseline is only replaced on a change, so its position goes stale during
// normal playback. The caller holds s.mu.
func (s *Server) current() *music.State {
	if s.state == nil || s.state.State != "playing" {
		return s.state
	}
	st := *s.state
	st.Position += time.Since(s.seenAt).Seconds()
	if st.Track != nil && st.Track.Duration > 0 {
		st.Position = min(st.Position, st.Track.Duration)
	}
	return &st
}

// SetListen records the address the bridge now serves on. The Host check and
// the menu follow it.
func (s *Server) SetListen(addr string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listen = addr
}

func (s *Server) listenAddr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listen
}

// Snapshot returns the current picture.
func (s *Server) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Snapshot{Listen: s.listen, Streams: len(s.streams), Health: s.health, State: s.current(), LastRefused: s.refused}
}

func (s *Server) noteRefused(peer netip.Addr) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused != peer.String() {
		s.refused = peer.String()
		s.log.Warn("refused connection", "address", s.refused)
	}
}

// changed ignores normal playback progress: only a position more than a second
// from where it should be counts.
func changed(old, now *music.State, elapsed time.Duration) bool {
	if old == nil || now == nil {
		return old != now
	}
	a, b := *old, *now
	expected := a.Position
	if a.State == "playing" {
		expected += elapsed.Seconds()
	}
	if math.Abs(b.Position-expected) > 1 {
		return true
	}
	a.Position, b.Position = 0, 0
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) != string(y)
}

// observe records a poll result and tells streams only what changed.
func (s *Server) observe(st *music.State, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := Health{OK: err == nil, Control: s.health.Control}
	if err != nil {
		h.Error, st = music.AsError(err), nil
	}
	healthChanged := h.OK != s.health.OK || (h.Error != nil && (s.health.Error == nil || h.Code != s.health.Code))
	stateChanged := changed(s.state, st, time.Since(s.seenAt))
	s.health = h
	if healthChanged {
		if h.Error != nil {
			s.log.Warn("Music unavailable", "code", h.Code, "message", h.Message)
		}
		s.send(event{"health", h})
	}
	if stateChanged {
		// The baseline moves only when sent, so slow drift still adds up.
		s.state, s.seenAt = st, time.Now()
		s.send(event{"state", st})
	}
}

// send delivers to every stream. The caller holds s.mu.
func (s *Server) send(e event) {
	for addr, st := range s.streams {
		select {
		case st.events <- e:
		default: // too slow: drop it, it will reconnect and resynchronise
			st.close()
			delete(s.streams, addr)
		}
	}
}

// Poll asks the local Music app: every 2 s while playing, 5 s otherwise, and
// just after the current track should end. Nothing here crosses the network.
func (s *Server) Poll(ctx context.Context) {
	for {
		st, ran, err := s.music.Poll(ctx)
		if ctx.Err() != nil {
			return
		}
		wait := 5 * time.Second
		switch {
		case !ran:
			wait = time.Second
		default:
			s.observe(st, err)
			if err != nil || st.State != "playing" {
				break
			}
			wait = 2 * time.Second
			if st.Track != nil {
				left := time.Duration((st.Track.Duration - st.Position + 0.3) * float64(time.Second))
				if left > 0 && left < wait {
					wait = left
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-time.After(wait):
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type result struct {
	ID    string       `json:"id,omitempty"`
	OK    bool         `json:"ok"`
	State *music.State `json:"state,omitempty"`
	*music.Error
}

// command answers HTTP 200 whenever the request was understood; "ok" carries
// the outcome.
func (s *Server) command(w http.ResponseWriter, r *http.Request) {
	var c music.Command
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&c); err != nil {
		refuse(w, http.StatusBadRequest, "bad_args", "body is not a command")
		return
	}
	res := result{ID: c.ID}
	if !s.store.Get().AllowControl {
		res.Error = &music.Error{Code: "control_disabled", Message: "remote control is switched off on this Mac"}
		writeJSON(w, http.StatusOK, res)
		return
	}
	st, err := s.music.Do(r.Context(), c)
	res.OK, res.State = err == nil, st
	if err != nil {
		res.Error = music.AsError(err)
		s.log.Warn("command failed", "command", c.Name, "code", res.Code)
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	writeJSON(w, http.StatusOK, res)
}

type data struct {
	OK   bool            `json:"ok"`
	Data json.RawMessage `json:"data"`
}

// playlistList is cached: listing is slow, so it happens once and on request.
func (s *Server) playlistList(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	cached := s.playlists
	s.mu.Unlock()
	if cached == nil || r.URL.Query().Get("refresh") == "true" {
		fresh, err := s.music.Library(r.Context(), "playlists")
		if err != nil {
			writeJSON(w, http.StatusOK, result{Error: music.AsError(err)})
			return
		}
		cached = fresh
		s.mu.Lock()
		s.playlists = fresh
		s.mu.Unlock()
	}
	writeJSON(w, http.StatusOK, data{true, cached})
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if q == "" || len(q) > 200 {
		refuse(w, http.StatusBadRequest, "bad_args", "q is required, up to 200 bytes")
		return
	}
	found, err := s.music.Library(r.Context(), "search", q)
	if err != nil {
		writeJSON(w, http.StatusOK, result{Error: music.AsError(err)})
		return
	}
	writeJSON(w, http.StatusOK, data{true, found})
}

// info names versions only: no host, user or paths.
func (s *Server) info(w http.ResponseWriter, _ *http.Request) {
	// features names optional abilities, so a client can tell an older bridge
	// that would silently ignore a newer option.
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "version": s.version, "api": 1,
		"features": []string{"play_track_once", "clear", "mute", "shuffle", "repeat"},
	})
}

// subscribe replaces any older stream from the same address, so a dropped
// connection never locks Companion out.
func (s *Server) subscribe(peer netip.Addr) (*stream, []event) {
	st := &stream{events: make(chan event, 16), done: make(chan struct{})}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old := s.streams[peer]; old != nil {
		old.close()
	}
	s.streams[peer] = st
	return st, []event{{"health", s.health}, {"state", s.current()}}
}

func (s *Server) unsubscribe(peer netip.Addr, st *stream) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streams[peer] == st {
		delete(s.streams, peer)
	}
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	peer, _ := peerAddr(r)
	st, first := s.subscribe(peer)
	defer s.unsubscribe(peer, st)

	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	write := func(e event) bool {
		b, _ := json.Marshal(e.data)
		_ = rc.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.name, b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	for _, e := range first {
		if !write(e) {
			return
		}
	}
	beat := time.NewTicker(s.heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-st.done:
			return
		case e := <-st.events:
			if !write(e) {
				return
			}
		case <-beat.C:
			if !write(event{"heartbeat", struct{}{}}) {
				return
			}
		}
	}
}

// Handler is the whole HTTP surface. There is no administration route.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/command", s.command)
	mux.HandleFunc("GET /v1/events", s.events)
	mux.HandleFunc("GET /v1/playlists", s.playlistList)
	mux.HandleFunc("GET /v1/search", s.search)
	mux.HandleFunc("GET /v1/info", s.info)
	return s.guard(mux)
}
