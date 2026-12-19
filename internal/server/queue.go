package server

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/ubahmapk/apple-music-bridge/internal/music"
)

const (
	// maxWaiting is how many commands may wait, in each of the two lanes.
	maxWaiting = 5
)

// waitExpiry is how long a command may wait for its turn. It is a variable so
// a test can shorten it.
var waitExpiry = 60 * time.Second

// repeatable names the commands for which a second identical request, while the
// first is still waiting, is a mistake. Next, previous, toggle and seek are not
// here: two presses are two actions.
var repeatable = map[string]bool{
	"open": true, "play": true, "pause": true, "clear": true, "mute": true, "unmute": true,
	"volume": true, "play_playlist": true, "play_track": true,
	"shuffle": true, "shuffle_mode": true, "repeat": true, "fade_out": true,
}

type outcome struct {
	state *music.State
	err   error
}

// entry is one command on its way through the queue.
type entry struct {
	cmd    music.Command
	urgent bool
	at     time.Time
	// queued is true when the caller was told "queued": its result then goes out
	// as an event. Otherwise the caller waits on done.
	queued bool
	done   chan outcome // holds the one result; never blocks the sender
}

// queue holds the commands waiting for Music, in two lanes, and the one
// running. One worker goroutine runs them, one at a time, urgent lane first.
type queue struct {
	mu      sync.Mutex
	wg      sync.WaitGroup
	running *entry
	cancel  context.CancelCauseFunc // cancels the running entry
	urgent  []*entry
	normal  []*entry
	worker  bool
	release func() // gives polling back when the worker ends
	closed  bool
	nextID  int
}

// admission says what became of a submitted command.
type admission struct {
	e        *entry
	position int // place among the waiting commands, urgent first; 0 if it runs at once
}

// isUrgent: pause and clear always are. fade_out never is, even if asked: an
// urgent command is never cut short by another urgent one, so an urgent fade
// could not be cancelled by pause.
func isUrgent(c music.Command) bool {
	return (c.Urgent && c.Name != "fade_out" && c.Name != "crossfade") || c.Name == "pause" || c.Name == "clear"
}

// sameRepeat reports whether b asks for exactly what a did, and asking twice is
// a mistake rather than two actions.
func sameRepeat(a, b music.Command) bool {
	if a.Name != b.Name || !repeatable[a.Name] {
		return false
	}
	x, _ := json.Marshal(a.Args)
	y, _ := json.Marshal(b.Args)
	return string(x) == string(y)
}

// submit admits a command. It runs at once if nothing is running or waiting;
// otherwise it waits its turn, or goes ahead of the waiting ones if it is
// urgent. pause and clear also drop everything waiting.
func (s *Server) submit(c music.Command) (admission, *music.Error) {
	q := &s.q
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return admission{}, &music.Error{Code: "busy", Message: "the bridge is shutting down"}
	}
	urgent := isUrgent(c)
	e := &entry{cmd: c, urgent: urgent, at: time.Now(), done: make(chan outcome, 1)}
	idle := q.running == nil && len(q.urgent) == 0 && len(q.normal) == 0

	var dropped []*entry
	var ctx context.Context
	var cancel context.CancelCauseFunc
	switch {
	case idle:
		// Nothing is waiting: the worker starts with this one, so it never
		// shows in the number waiting.
		ctx, cancel = context.WithCancelCause(context.Background())
		q.running, q.cancel = e, cancel
	case urgent:
		if len(q.urgent) >= maxWaiting {
			q.mu.Unlock()
			return admission{}, &music.Error{Code: "queue_full", Message: "too many urgent commands are waiting"}
		}
		if c.Name == "pause" || c.Name == "clear" {
			dropped = append(append(dropped, q.urgent...), q.normal...)
			q.urgent, q.normal = nil, nil
		}
		// A command that is itself urgent is never cut short by another.
		if q.running != nil && !q.running.urgent && q.cancel != nil {
			q.cancel(music.ErrPreempted)
		}
		q.urgent = append(q.urgent, e)
	default:
		if n := len(q.normal); n > 0 && sameRepeat(q.normal[n-1].cmd, c) {
			q.mu.Unlock()
			return admission{}, &music.Error{Code: "duplicate", Message: "the same command is already waiting"}
		}
		if len(q.normal) >= maxWaiting {
			q.mu.Unlock()
			return admission{}, &music.Error{Code: "queue_full", Message: "too many commands are waiting; try again shortly"}
		}
		q.normal = append(q.normal, e)
	}

	adm := admission{e: e}
	if !idle {
		e.queued = true
		if e.cmd.ID == "" {
			q.nextID++
			e.cmd.ID = fmt.Sprintf("q%d", q.nextID)
		}
		adm.position = len(q.normal) + len(q.urgent)
		if urgent {
			adm.position = len(q.urgent)
		}
	}
	if idle {
		q.worker = true
		q.release = s.music.Hold()
		q.wg.Add(1)
		go s.drain(ctx, cancel, e)
	}
	q.mu.Unlock()

	for _, d := range dropped {
		s.finish(d, nil, &music.Error{Code: "canceled", Message: "dropped from the queue by " + c.Name})
	}
	s.announceQueue()
	return adm, nil
}

// next takes what runs now: the first urgent command, else the first normal
// one. Commands that waited too long are answered "expired" and passed over.
// With nothing left it ends the worker and returns nil.
func (s *Server) next() (*entry, context.Context, context.CancelCauseFunc) {
	q := &s.q
	q.mu.Lock()
	var expired []*entry
	var e *entry
	for e == nil {
		var c *entry
		switch {
		case len(q.urgent) > 0:
			c, q.urgent = q.urgent[0], q.urgent[1:]
		case len(q.normal) > 0:
			c, q.normal = q.normal[0], q.normal[1:]
		default:
			q.running, q.cancel, q.worker = nil, nil, false
			if q.release != nil {
				q.release()
				q.release = nil
			}
			q.mu.Unlock()
			s.expire(expired)
			return nil, nil, nil
		}
		if c.queued && time.Since(c.at) > waitExpiry {
			expired = append(expired, c)
			continue
		}
		e = c
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	q.running, q.cancel = e, cancel
	q.mu.Unlock()
	s.expire(expired)
	return e, ctx, cancel
}

func (s *Server) expire(list []*entry) {
	for _, e := range list {
		s.finish(e, nil, &music.Error{Code: "expired", Message: "the command waited too long and was dropped"})
	}
}

// drain is the worker: it runs commands until none are left.
func (s *Server) drain(ctx context.Context, cancel context.CancelCauseFunc, e *entry) { //nolint:contextcheck // commands run on the bridge's own context: they outlive the request that queued them
	defer s.q.wg.Done()
	for {
		if e == nil {
			s.music.Settle(context.Background()) // a fade that was cut short may owe the volume
			s.announceQueue()
			s.wakePoll()
			return
		}
		st, err := s.runEntry(ctx, e)
		cancel(nil)
		if err == nil && st != nil {
			s.observe(st, nil)
		}
		s.finish(e, st, err)
		e, ctx, cancel = s.next()
		s.announceQueue()
	}
}

// runEntry runs one command, if remote control is still on and no update is
// swapping the app.
func (s *Server) runEntry(ctx context.Context, e *entry) (*music.State, error) {
	if !s.store.Get().AllowControl {
		off := &music.Error{Code: "control_disabled", Message: "remote control is switched off on this Mac"}
		s.dropWaiting(off)
		return nil, off
	}
	if !s.gate.TryRLock() {
		busy := &music.Error{Code: "busy", Message: "the bridge is restarting to finish an update"}
		s.dropWaiting(busy)
		return nil, busy
	}
	defer s.gate.RUnlock()
	s.running.Add(1)
	defer s.running.Add(-1)
	st, err := s.music.Do(ctx, e.cmd)
	if err != nil {
		s.log.Warn("command failed", "command", e.cmd.Name, "code", music.AsError(err).Code)
	}
	return st, err
}

// finish reports a command's result: to the caller waiting for it, or as an
// event if the caller was told "queued".
func (s *Server) finish(e *entry, st *music.State, err error) {
	if e.queued {
		res := result{ID: e.cmd.ID, OK: err == nil, State: st}
		if err != nil {
			res.Error = music.AsError(err)
		}
		s.mu.Lock()
		s.send(event{"command_result", res})
		s.mu.Unlock()
	}
	e.done <- outcome{st, err}
	s.wakePoll()
}

func (s *Server) wakePoll() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// dropWaiting answers every waiting command with err and returns how many there
// were. A running command is left alone.
func (s *Server) dropWaiting(err *music.Error) int {
	q := &s.q
	q.mu.Lock()
	dropped := append(append([]*entry(nil), q.urgent...), q.normal...)
	q.urgent, q.normal = nil, nil
	q.mu.Unlock()
	for _, d := range dropped {
		s.finish(d, nil, err)
	}
	s.announceQueue()
	return len(dropped)
}

// waiting is how many commands are waiting, not counting the one running.
func (s *Server) waiting() int {
	s.q.mu.Lock()
	defer s.q.mu.Unlock()
	return len(s.q.urgent) + len(s.q.normal)
}

// queueBusy is true while any command is running or waiting.
func (s *Server) queueBusy() bool {
	s.q.mu.Lock()
	defer s.q.mu.Unlock()
	return s.q.running != nil || len(s.q.urgent)+len(s.q.normal) > 0
}

type queueEvent struct {
	Waiting int `json:"waiting"`
}

// announceQueue tells every stream the number waiting, when it has changed.
func (s *Server) announceQueue() {
	n := s.waiting()
	s.mu.Lock()
	defer s.mu.Unlock()
	if n == s.queueSeen {
		return
	}
	s.queueSeen = n
	s.send(event{"queue", queueEvent{n}})
}

// Close stops the queue for good: waiting commands are dropped, the running one
// is cancelled, and it returns when the worker has finished.
func (s *Server) Close() {
	q := &s.q
	q.mu.Lock()
	q.closed = true
	if q.running != nil && q.cancel != nil {
		q.cancel(music.ErrPreempted)
	}
	q.mu.Unlock()
	s.dropWaiting(&music.Error{Code: "canceled", Message: "the bridge is shutting down"})
	q.wg.Wait()
	s.music.Settle(context.Background())
}
