package music

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// A fade ends with the player stopped and the volume at 0. The level before the
// fade is "owed": the bridge puts it back, never the script, because a
// cancelled script cannot. One rule governs all of this: the bridge never
// raises the volume of a song that is playing. The only raise is the last step
// of a fade, after the song is stopped and unloaded.

const (
	// fadeSlack is how long past its length a fade may run before it is called hung.
	fadeSlack = 5 * time.Second
	// fadeWhole bounds the whole command past the fade: status, stop, restore.
	fadeWhole = 15 * time.Second
	// staleAfter is how old a saved volume may be and still be put back at
	// start. Beyond that a person may have set the volume since.
	staleAfter = 10 * time.Minute
)

// savedFade is the file kept while a volume is owed.
type savedFade struct {
	Level int       `json:"level"`
	At    time.Time `json:"at"`
	Until time.Time `json:"until"` // when a script still running from this fade must have ended
}

// SetFadeFile says where the owed volume is saved. Call it before any command.
func (m *Music) SetFadeFile(path string) {
	m.mu.Lock()
	m.fadeFile = path
	m.mu.Unlock()
}

// setOwed records the level to put back, in memory and on disk.
func (m *Music) setOwed(level int, until time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if path := m.fadeFile; path != "" {
		b, _ := json.Marshal(savedFade{Level: level, At: now, Until: until})
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, b, 0o600); err != nil {
			return &Error{"script_error", "cannot save the volume to restore: " + err.Error()}
		}
		if err := os.Rename(tmp, path); err != nil {
			_ = os.Remove(tmp)
			return &Error{"script_error", "cannot save the volume to restore: " + err.Error()}
		}
	}
	m.owed, m.owedAt = level, now
	return nil
}

// dropOwed gives up the owed volume without setting it, because a song is
// playing and the bridge never raises one. The level is kept as the one Unmute
// returns to, so a single press brings the volume back.
func (m *Music) dropOwed() {
	m.mu.Lock()
	if m.owed > 0 {
		m.unmuteTo = m.owed
	}
	m.mu.Unlock()
	m.clearOwed()
}

// clearOwed forgets the owed volume.
func (m *Music) clearOwed() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.owed = 0
	if m.fadeFile != "" {
		_ = os.Remove(m.fadeFile)
	}
}

func (m *Music) owedLevel() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.owed
}

// fade runs fade_out. The caller holds the slot and has read the state.
func (m *Music) fade(ctx context.Context, c Command, args []string, before *State, berr error) (*State, error) {
	if before == nil {
		return nil, berr
	}
	if before.State != "playing" {
		return before, &Error{"not_playing", "Music is not playing"}
	}
	seconds, _ := c.Args["seconds"].(float64)
	length := time.Duration(seconds * float64(time.Second))
	ctx, cancel := context.WithTimeout(ctx, length+fadeWhole)
	defer cancel()

	// After a fade that did not finish, the volume now is not the level to return to.
	level := before.Volume
	if o := m.owedLevel(); o > 0 {
		level = o
	}
	if level > 0 {
		if err := m.setOwed(level, time.Now().Add(length+fadeSlack)); err != nil {
			return before, err
		}
	}
	if _, err := m.run(ctx, length+fadeSlack, args...); err != nil {
		return before, err // owed stays; Do's deferred settle or the next command deals with it
	}
	if level > 0 {
		if _, err := m.run(ctx, transportTimeout, "volume", strconv.Itoa(level)); err != nil {
			return before, err
		}
	}
	deadline := time.Now().Add(confirmFor)
	for {
		now, err := m.status(ctx)
		if err == nil && now.State == "stopped" && math.Abs(float64(now.Volume-level)) <= 1 {
			m.clearOwed()
			return now, nil
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			if err != nil {
				return now, err
			}
			return now, &Error{"not_confirmed", "the fade finished but Music's state does not match"}
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// settle deals with a volume still owed, once. If the player is not playing,
// the volume is put back; if it is playing (or the state cannot be read as
// anything but playing), the debt is dropped and the volume left alone. It
// reports whether it set the volume. The caller holds the slot. If Music
// cannot be read at all, the debt is kept.
func (m *Music) settle(ctx context.Context) bool {
	level := m.owedLevel()
	if level == 0 {
		return false
	}
	st, err := m.status(ctx)
	if err != nil {
		return false
	}
	if st.State == "playing" {
		m.dropOwed()
		return false
	}
	if _, err := m.run(ctx, transportTimeout, "volume", strconv.Itoa(level)); err != nil {
		return false
	}
	m.clearOwed()
	return true
}

// Settle is settle for callers without the slot: the queue calls it when its
// worker ends, and the server when it shuts down.
func (m *Music) Settle(ctx context.Context) {
	if m.owedLevel() == 0 {
		return
	}
	if err := m.acquire(ctx, commandWait); err != nil {
		return
	}
	defer m.release()
	m.settle(ctx)
}

// RestoreOnStart reads a volume saved by an earlier run, which was cut off
// mid-fade. A file older than ten minutes is discarded: a person may have
// changed the volume since. It waits for any script left running from that
// fade, then puts the level back only if nothing is playing.
func (m *Music) RestoreOnStart(ctx context.Context) {
	m.mu.Lock()
	path := m.fadeFile
	m.mu.Unlock()
	if path == "" {
		return
	}
	b, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return
	}
	var f savedFade
	if json.Unmarshal(b, &f) != nil || f.Level <= 0 || f.Level > 100 || time.Since(f.At) > staleAfter {
		_ = os.Remove(path)
		return
	}
	m.mu.Lock()
	if m.owed == 0 {
		m.owed, m.owedAt = f.Level, f.At
	}
	m.mu.Unlock()
	if wait := time.Until(f.Until); wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}
	}
	release := m.Hold()
	defer release()
	if err := m.acquire(ctx, commandWait); err != nil {
		return
	}
	defer m.release()
	if st, err := m.status(ctx); err == nil && st.Volume >= f.Level {
		m.clearOwed() // already back at or above the saved level: nothing to put back
		return
	}
	m.settle(ctx)
}

// Time limits for a crossfade. The whole command fits inside the queue's 60 s
// expiry, so a waiting command is not dropped behind one that ends normally.
const (
	rampSlack     = 3 * time.Second
	switchTimeout = 8 * time.Second
	crossWhole    = 25 * time.Second
)

// switchConfirm is how long a switch has to show. A variable so a test can shorten it.
var switchConfirm = 5 * time.Second

// CrossfadeBound is the longest a crossfade of this many seconds can run, which
// is what other commands may have to wait behind.
func CrossfadeBound(seconds float64) time.Duration {
	return time.Duration(seconds*float64(time.Second)) + crossWhole
}

func notPlaying() *Error { return &Error{"not_playing", "Music is not playing"} }

// crossfade fades down, switches while silent, then fades up. The caller holds
// the slot and has read the state. See the plan for #26: nothing here raises a
// song that is playing except the last ramp, after a confirmed switch; every
// failure leaves the volume where it is and keeps the level for Unmute.
func (m *Music) crossfade(ctx context.Context, c Command, before *State, berr error) (*State, error) {
	if before == nil {
		return nil, berr
	}
	if before.State != "playing" {
		return before, notPlaying()
	}
	seconds, _ := c.Args["seconds"].(float64)
	length := time.Duration(seconds * float64(time.Second))
	half := length / 2
	halfArg := strconv.FormatFloat(seconds/2, 'f', -1, 64)
	ctx, cancel := context.WithTimeout(ctx, CrossfadeBound(seconds))
	defer cancel()
	kind, id, _ := crossfadeTarget(c)

	// A missing target is found while the music is still audible.
	if kind != "" {
		if _, err := m.run(ctx, switchTimeout, "exists", kind, id); err != nil {
			return before, err
		}
	}
	// A debt left by a cut-short fade belongs to a song that is playing: give
	// it up, keeping the level for Unmute. The way back is the volume heard now.
	m.dropOwed()
	level := before.Volume

	if level > 0 {
		if err := m.setOwed(level, time.Now().Add(half+rampSlack+switchTimeout+switchConfirm+half+rampSlack+fadeSlack)); err != nil {
			return before, err
		}
		if _, err := m.run(ctx, half+rampSlack, "ramp", halfArg, "0"); err != nil {
			return before, err
		}
	}

	// The song may have moved on or ended while the volume came down.
	mid, err := m.status(ctx)
	if err != nil {
		return before, err
	}
	if mid.State != "playing" {
		return mid, notPlaying() // nothing is chosen; the volume settles because nothing plays
	}
	switch {
	case kind == "" && trackID(mid) != trackID(before):
		// the next song has already started on its own; that is the skip
	case kind == "":
		if _, err := m.run(ctx, switchTimeout, "next"); err != nil {
			return mid, err
		}
	case kind == "track":
		if _, err := m.run(ctx, switchTimeout, "play_track", id); err != nil {
			return mid, err
		}
	default:
		if _, err := m.run(ctx, switchTimeout, "play_playlist", id); err != nil {
			return mid, err
		}
	}
	now, err := m.confirmSwitch(ctx, kind, id, before, mid)
	if err != nil {
		return now, err
	}

	if level > 0 {
		if err := m.setOwed(level, time.Now().Add(half+rampSlack+fadeSlack)); err != nil {
			return now, err
		}
		if _, err := m.run(ctx, half+rampSlack, "ramp", halfArg, strconv.Itoa(level)); err != nil {
			return now, err
		}
	}
	final, err := m.status(ctx)
	if err != nil {
		return now, err
	}
	if final.State != "playing" || (level > 0 && math.Abs(float64(final.Volume-level)) > 1) {
		return final, &Error{"not_confirmed", "the crossfade finished but Music's state does not match"}
	}
	m.clearOwed()
	return final, nil
}

// confirmSwitch waits for the switch to show. It uses the same test as the
// plain commands, plus proof that a target was started again if it was already
// the current one.
func (m *Music) confirmSwitch(ctx context.Context, kind, id string, before, mid *State) (*State, error) {
	check := Command{Name: "next"}
	ref := before // a skipped song counts, also when it moved on by itself
	switch kind {
	case "track":
		check, ref = Command{Name: "play_track", Args: map[string]any{"id": id}}, mid
	case "playlist":
		check, ref = Command{Name: "play_playlist", Args: map[string]any{"id": id}}, mid
	}
	deadline := time.Now().Add(switchConfirm)
	for {
		now, err := m.status(ctx)
		if err == nil && confirmed(check, ref, now) && restarted(kind, mid, now) {
			return now, nil
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			if err != nil {
				return now, err
			}
			return now, &Error{"not_confirmed", "Music accepted the switch but its state does not match"}
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// restarted is extra proof for a target that may already have been current: a
// song starts near its beginning; a playlist shows a different song or a
// position that went back.
func restarted(kind string, mid, now *State) bool {
	switch kind {
	case "track":
		return now.Position < 5
	case "playlist":
		if mid.Playlist == nil || now.Playlist == nil || mid.Playlist.ID != now.Playlist.ID {
			return true
		}
		return trackID(now) != trackID(mid) || now.Position < mid.Position-5
	}
	return true
}
