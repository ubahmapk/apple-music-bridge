// Package music drives the macOS Music app through one fixed script.
package music

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed music.js
var script []byte

// Track is a song. Duration is only set for the current track.
type Track struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Artist   string  `json:"artist"`
	Album    string  `json:"album"`
	Duration float64 `json:"duration,omitempty"`
}

// Playlist is a user playlist.
type Playlist struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// State is what Music is doing now.
type State struct {
	State    string    `json:"state"`
	Volume   int       `json:"volume"`
	Muted    bool      `json:"muted"` // volume is 0
	Position float64   `json:"position"`
	Track    *Track    `json:"track"`
	Playlist *Playlist `json:"playlist"`
	// Settings of all of Music. Left out if Music would not say.
	Shuffle     *bool  `json:"shuffle,omitempty"`
	ShuffleMode string `json:"shuffle_mode,omitempty"` // songs, albums or groupings
	Repeat      string `json:"repeat,omitempty"`       // off, one or all
}

// Error is a failure with a stable code that Companion can show.
type Error struct {
	Code    string `json:"error_code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// AsError turns any error into an *Error.
func AsError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return &Error{"internal", err.Error()}
}

// Command is a request to change what Music is doing.
type Command struct {
	ID   string         `json:"id"`
	Name string         `json:"name"`
	Args map[string]any `json:"args"`
	// Urgent asks the bridge to run this ahead of anything waiting, and to
	// cancel the command now running.
	Urgent bool `json:"urgent,omitempty"`
}

// Validate reports whether c is a known command with good arguments, without
// running it.
func Validate(c Command) error {
	_, err := scriptArgs(c)
	return err
}

// Timeouts for running a script. Waiting for a turn is timed separately.
const (
	statusTimeout    = 5 * time.Second
	transportTimeout = 5 * time.Second
	startTimeout     = 15 * time.Second
	libraryTimeout   = 30 * time.Second

	commandWait = 10 * time.Second
	libraryWait = 30 * time.Second

	confirmFor = 3 * time.Second
	// emptyConfirmFor is how long to wait for a transport command when Music has
	// nothing loaded. Such a command nearly always changes nothing, and the person
	// pressing the button is waiting to be told.
	emptyConfirmFor = 1 * time.Second
)

// ErrPreempted is the cause a caller gives when it cancels a running command or
// library read to let something more urgent through. The caller sees the code
// "canceled".
var ErrPreempted = errors.New("preempted by a command")

func preempted() *Error { return &Error{"canceled", "a command took priority; ask again"} }

// Music runs at most one script at a time.
type Music struct {
	bin  string
	slot chan struct{}

	mu            sync.Mutex
	commands      int // commands waiting or running
	cancelLibrary context.CancelCauseFunc
	unmuteTo      int // the volume before the last mute

	fadeFile string    // where the volume owed after a fade is saved; empty keeps it in memory only
	owed     int       // the volume to put back after a fade that did not finish; 0 if none
	owedAt   time.Time // when the fade that set owed began
}

// New uses the given osascript binary.
func New(bin string) *Music { return &Music{bin: bin, slot: make(chan struct{}, 1)} }

func (m *Music) acquire(ctx context.Context, wait time.Duration) error {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case m.slot <- struct{}{}:
		return nil
	case <-timer.C:
		return &Error{"busy", "another script is still running"}
	case <-ctx.Done():
		return &Error{"canceled", "request abandoned"}
	}
}

func (m *Music) release() { <-m.slot }

type reply struct {
	OK   bool            `json:"ok"`
	Data json.RawMessage `json:"data"`
	Error
}

// run executes the script. The caller holds the slot.
func (m *Music) run(ctx context.Context, timeout time.Duration, args ...string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, m.bin, append([]string{"-l", "JavaScript", "-"}, args...)...) //nolint:gosec // m.bin is osascript, set by the program; values travel as argv, never as script text
	var out, errOut bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(script), &out, &errOut
	// Own process group, so a deadline kills everything the call started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second

	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errOut.String())
		switch {
		case errors.Is(context.Cause(ctx), ErrPreempted):
			return nil, preempted()
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return nil, &Error{"timeout", "Music did not respond"}
		case ctx.Err() != nil:
			return nil, &Error{"canceled", "request abandoned"}
		case strings.Contains(msg, "-1743"):
			return nil, &Error{"permission_denied", "macOS has not allowed this app to control Music"}
		}
		return nil, &Error{"script_error", fmt.Sprintf("%v: %s", err, msg)}
	}
	var r reply
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		return nil, &Error{"script_error", "unreadable script output"}
	}
	if !r.OK {
		return nil, &r.Error
	}
	return r.Data, nil
}

func (m *Music) status(ctx context.Context) (*State, error) {
	data, err := m.run(ctx, statusTimeout, "status")
	if err != nil {
		return nil, err
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, &Error{"script_error", "unreadable status"}
	}
	s.Muted = s.Volume == 0
	return &s, nil
}

// Status reads the player.
func (m *Music) Status(ctx context.Context) (*State, error) {
	if err := m.acquire(ctx, statusTimeout); err != nil {
		return nil, err
	}
	defer m.release()
	return m.status(ctx)
}

// Poll reads the player only if nothing else is running or waiting. A skipped
// poll is never queued.
func (m *Music) Poll(ctx context.Context) (s *State, ran bool, err error) {
	m.mu.Lock()
	waiting := m.commands > 0
	m.mu.Unlock()
	if waiting {
		return nil, false, nil
	}
	select {
	case m.slot <- struct{}{}:
	default:
		return nil, false, nil
	}
	defer m.release()
	s, err = m.status(ctx)
	return s, true, err
}

// Library runs a slow read (playlists, search). A command cancels it.
func (m *Music) Library(ctx context.Context, args ...string) (json.RawMessage, error) {
	if err := m.acquire(ctx, libraryWait); err != nil {
		return nil, err
	}
	defer m.release()

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	m.mu.Lock()
	if m.commands > 0 {
		m.mu.Unlock()
		return nil, preempted()
	}
	m.cancelLibrary = cancel
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.cancelLibrary = nil
		m.mu.Unlock()
	}()
	return m.run(ctx, libraryTimeout, args...)
}

// scriptArgs checks a command and turns it into the script's arguments.
func scriptArgs(c Command) ([]string, error) {
	bad := func(msg string) ([]string, error) { return nil, &Error{"bad_args", msg} }
	number := func(key string, lo, hi float64) ([]string, error) {
		v, ok := c.Args[key].(float64)
		if !ok || v < lo || v > hi {
			return bad(fmt.Sprintf("%s must be a number from %g to %g", key, lo, hi))
		}
		return []string{c.Name, strconv.FormatFloat(v, 'f', -1, 64)}, nil
	}
	choice := func(allowed ...string) ([]string, error) {
		v, ok := c.Args["mode"].(string)
		if !ok || !slices.Contains(allowed, v) {
			return bad("mode must be one of " + strings.Join(allowed, ", "))
		}
		return []string{c.Name, v}, nil
	}
	switch c.Name {
	case "open", "play", "pause", "clear", "toggle", "next", "previous", "mute", "unmute":
		return []string{c.Name}, nil
	case "shuffle":
		on, ok := c.Args["on"].(bool)
		if !ok {
			return bad("on must be true or false")
		}
		return []string{c.Name, strconv.FormatBool(on)}, nil
	case "shuffle_mode":
		return choice("songs", "albums", "groupings")
	case "repeat":
		return choice("off", "one", "all")
	case "volume":
		return number("level", 0, 100)
	case "fade_out":
		return number("seconds", 1, 30)
	case "crossfade":
		if _, err := number("seconds", 1, 30); err != nil {
			return nil, err
		}
		kind, id, err := crossfadeTarget(c)
		if err != nil {
			return nil, err
		}
		seconds, _ := c.Args["seconds"].(float64)
		args := []string{c.Name, strconv.FormatFloat(seconds, 'f', -1, 64)}
		if kind != "" {
			args = append(args, kind, id)
		}
		return args, nil
	case "seek":
		return number("seconds", 0, 86400)
	case "play_playlist", "play_track":
		id, _ := c.Args["id"].(string)
		if len(id) != 16 || strings.Trim(id, "0123456789ABCDEF") != "" {
			return bad("id must be a 16-character persistent ID")
		}
		once, present := c.Args["once"]
		if !present {
			return []string{c.Name, id}, nil
		}
		if on, isBool := once.(bool); c.Name != "play_track" || !isBool {
			return bad("once must be true or false, and applies to play_track only")
		} else if on {
			return []string{c.Name, id, "once"}, nil
		}
		return []string{c.Name, id}, nil
	}
	return nil, &Error{"bad_command", "unknown command"}
}

// crossfadeTarget reads the optional target of a crossfade: "track" or
// "playlist" and its id, or "" for the next song.
func crossfadeTarget(c Command) (kind, id string, err error) {
	for _, k := range []string{"track", "playlist"} {
		v, present := c.Args[k]
		if !present {
			continue
		}
		s, _ := v.(string)
		if len(s) != 16 || strings.Trim(s, "0123456789ABCDEF") != "" {
			return "", "", &Error{"bad_args", k + " must be a 16-character persistent ID"}
		}
		if kind != "" {
			return "", "", &Error{"bad_args", "give a track or a playlist, not both"}
		}
		kind, id = k, s
	}
	return kind, id, nil
}

func trackID(s *State) string {
	if s == nil || s.Track == nil {
		return ""
	}
	return s.Track.ID
}

// movedOn reports whether a song is loaded that was not loaded before.
func movedOn(before, now *State) bool {
	return trackID(now) != "" && trackID(now) != trackID(before)
}

// confirmed reports whether the state now matches what the command asked for.
func confirmed(c Command, before, now *State) bool {
	switch c.Name {
	case "play":
		return now.State == "playing"
	case "pause":
		return now.State != "playing"
	case "clear":
		return now.State == "stopped"
	case "toggle":
		return before == nil || now.State != before.State
	case "next", "previous": // a different song, and it is playing
		return movedOn(before, now) && now.State == "playing"
	case "volume":
		level, _ := c.Args["level"].(float64)
		return math.Abs(float64(now.Volume)-level) <= 1
	case "shuffle":
		return now.Shuffle != nil && *now.Shuffle == c.Args["on"]
	case "shuffle_mode":
		return now.ShuffleMode == c.Args["mode"]
	case "repeat":
		return now.Repeat == c.Args["mode"]
	case "mute":
		return now.Volume == 0
	case "unmute":
		return now.Volume > 0
	case "seek":
		seconds, _ := c.Args["seconds"].(float64)
		d := now.Position - seconds
		return d > -1 && d < 4
	case "play_playlist":
		return now.State == "playing" && now.Playlist != nil && now.Playlist.ID == c.Args["id"]
	case "play_track":
		return now.State == "playing" && trackID(now) == c.Args["id"]
	}
	return true
}

// confirmWindow is how long Do waits for the result of c, given the state
// before it. A transport command on a Music with no track loaded gets the short
// window.
func confirmWindow(c Command, before *State) time.Duration {
	switch c.Name {
	case "play", "toggle", "next", "previous":
		if before != nil && before.State == "stopped" && before.Track == nil {
			return emptyConfirmFor
		}
	}
	return confirmFor
}

// defaultUnmuteVolume is used when there is no earlier level to put back, for
// example after the bridge was restarted while muted.
const defaultUnmuteVolume = 30

// muteArgs turns mute and unmute into volume changes. Music's own mute setting
// does not work: setting it only drops the volume to 0 and it still reads
// false. So mute is volume 0, and unmute puts back the level from before.
func (m *Music) muteArgs(c Command, before *State, args []string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch c.Name {
	case "mute":
		// After a fade that did not finish, "before" is the middle of the fade;
		// the level to come back to is the one from before it.
		if m.owed > 0 {
			m.unmuteTo = m.owed
		} else if before != nil && before.Volume > 0 {
			m.unmuteTo = before.Volume
		}
		return []string{"volume", "0"}
	case "unmute":
		if m.owed > 0 {
			return []string{"volume", strconv.Itoa(m.owed)} // the operator asked for sound
		}
		if before != nil && before.Volume > 0 {
			return []string{"volume", strconv.Itoa(before.Volume)} // already audible
		}
		level := m.unmuteTo
		if level <= 0 {
			level = defaultUnmuteVolume
		}
		return []string{"volume", strconv.Itoa(level)}
	}
	return args
}

// Hold makes polling and library reads stand down until release is called, as
// they do while a command runs. A queue holds it for as long as it has work.
func (m *Music) Hold() (release func()) {
	m.mu.Lock()
	m.commands++
	if m.cancelLibrary != nil {
		m.cancelLibrary(ErrPreempted)
	}
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		m.commands--
		m.mu.Unlock()
	}
}

// Do runs a command, then re-reads Music until the result shows or time runs
// out. It keeps its turn for the whole sequence. On a mismatch, playback is
// left as it is. If ctx is cancelled with ErrPreempted, the script is killed and
// the answer is "canceled".
func (m *Music) Do(ctx context.Context, c Command) (st *State, err error) {
	defer func() {
		if err != nil && errors.Is(context.Cause(ctx), ErrPreempted) {
			err = preempted()
		}
	}()
	args, err := scriptArgs(c)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	m.commands++
	if m.cancelLibrary != nil {
		m.cancelLibrary(ErrPreempted)
	}
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.commands--
		m.mu.Unlock()
	}()

	if err := m.acquire(ctx, commandWait); err != nil {
		return nil, err
	}
	defer m.release()
	defer func() {
		// A fade that did not finish leaves a volume owed. Settle it unless this
		// command was itself cancelled; whatever cancelled it will settle.
		if ctx.Err() == nil && m.settle(ctx) {
			if now, serr := m.status(ctx); serr == nil {
				st = now
			}
		}
	}()

	before, berr := m.status(ctx)
	switch c.Name {
	case "fade_out":
		return m.fade(ctx, c, args, before, berr)
	case "crossfade":
		return m.crossfade(ctx, c, before, berr)
	}
	// With nothing loaded there is nothing to skip from. Music would load a
	// song anyway, paused, and the next skip would then start it.
	if (c.Name == "next" || c.Name == "previous") && before != nil && before.State != "playing" && before.Track == nil {
		return before, &Error{"not_confirmed", "nothing is loaded, so there is no next or previous song"}
	}
	args = m.muteArgs(c, before, args)
	timeout := transportTimeout
	if strings.HasPrefix(c.Name, "play_") || c.Name == "open" {
		timeout = startTimeout
	}
	if _, err := m.run(ctx, timeout, args...); err != nil {
		return before, err
	}
	if c.Name == "volume" || c.Name == "mute" || c.Name == "unmute" {
		m.clearOwed() // the operator chose a level; the one owed no longer applies
	}
	deadline := time.Now().Add(confirmWindow(c, before))
	played := false
	for {
		now, err := m.status(ctx)
		// A paused Music changes songs and stays paused, so start it.
		// Only when a song was loaded before and a different one is now: after
		// clear, a skip can load a song, and the bridge never chooses music.
		if err == nil && (c.Name == "next" || c.Name == "previous") && !played && trackID(before) != "" && movedOn(before, now) && now.State != "playing" {
			if _, err := m.run(ctx, transportTimeout, "play"); err != nil {
				return now, err
			}
			played = true
			deadline = time.Now().Add(confirmFor)
			continue
		}
		if err == nil && confirmed(c, before, now) {
			return now, nil
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			if err != nil {
				return now, err
			}
			return now, &Error{"not_confirmed", "Music accepted the command but its state does not match"}
		}
		time.Sleep(250 * time.Millisecond)
	}
}
