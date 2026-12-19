package music

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const (
	trackA = "00000000000000C1"
	listB  = "00000000000000D1"
)

func cross(seconds float64, extra map[string]any) Command {
	args := map[string]any{"seconds": seconds}
	for k, v := range extra {
		args[k] = v
	}
	return Command{Name: "crossfade", Args: args}
}

func (r *rig) unmuteLevel() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.unmuteTo
}

func TestCrossfadeBounds(t *testing.T) {
	for _, args := range []map[string]any{
		nil, {}, {"seconds": 0.0}, {"seconds": 31.0}, {"seconds": "5"},
		{"seconds": 5.0, "track": trackA, "playlist": listB},
		{"seconds": 5.0, "track": "xyz"},
		{"seconds": 5.0, "playlist": 7.0},
	} {
		if err := Validate(Command{Name: "crossfade", Args: args}); code(err) != "bad_args" {
			t.Errorf("%v: %v", args, err)
		}
	}
	for _, args := range []map[string]any{{"seconds": 1.0}, {"seconds": 30.0, "track": trackA}, {"seconds": 6.0, "playlist": listB}} {
		if err := Validate(Command{Name: "crossfade", Args: args}); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestCrossfadeNeedsAPlayingSong(t *testing.T) {
	for _, state := range []string{"paused", "stopped"} {
		r := newRig(t, 40, state)
		if _, err := r.Do(context.Background(), cross(2, nil)); code(err) != "not_playing" || r.log() != "" {
			t.Errorf("%s: %v, log %q", state, err, r.log())
		}
	}
	r := newRig(t, 40, "playing")
	r.put("down", "")
	if _, err := r.Do(context.Background(), cross(2, nil)); code(err) != "not_running" || r.log() != "" {
		t.Errorf("status failure: %v, log %q", err, r.log())
	}
}

// Ramp down, then switch at volume 0, then ramp up to the volume read at the start.
func TestCleanCrossfadeToTheNextSong(t *testing.T) {
	r := newRig(t, 40, "playing")
	st, err := r.Do(context.Background(), cross(2, nil))
	if err != nil || st.State != "playing" || st.Volume != 40 || trackID(st) != "00000000000000A2" {
		t.Fatalf("%v %+v", err, st)
	}
	if got := r.log(); got != "ramp 1 0 from=40,next vol=0,ramp 1 40 from=0" && got != "ramp 1 0 from=40,next vol=0,ramp 1 40 from=0," {
		t.Errorf("log: %q", got)
	}
	if r.exists("fade-volume") || r.owedLevel() != 0 {
		t.Error("the owed volume was not cleared")
	}
}

func TestCrossfadeToATrackAndToAPlaylist(t *testing.T) {
	r := newRig(t, 40, "playing")
	st, err := r.Do(context.Background(), cross(2, map[string]any{"track": trackA}))
	if err != nil || trackID(st) != trackA || st.Volume != 40 {
		t.Fatalf("track: %v %+v", err, st)
	}
	if want := "exists track " + trackA + ",ramp 1 0 from=40,play_track " + trackA + " vol=0,ramp 1 40 from=0"; strings.TrimSuffix(r.log(), ",") != want {
		t.Errorf("track log: %q", r.log())
	}

	r = newRig(t, 40, "playing")
	st, err = r.Do(context.Background(), cross(2, map[string]any{"playlist": listB}))
	if err != nil || st.Playlist == nil || st.Playlist.ID != listB || st.Volume != 40 {
		t.Fatalf("playlist: %v %+v", err, st)
	}
	if want := "exists playlist " + listB + ",ramp 1 0 from=40,play_playlist " + listB + " vol=0,ramp 1 40 from=0"; strings.TrimSuffix(r.log(), ",") != want {
		t.Errorf("playlist log: %q", r.log())
	}
}

// A target that is not there is found before anything is lowered.
func TestCrossfadeToAMissingTargetChangesNothing(t *testing.T) {
	r := newRig(t, 40, "playing")
	r.put("missing", "")
	_, err := r.Do(context.Background(), cross(2, map[string]any{"track": trackA}))
	if code(err) != "not_found" || r.vol() != 40 || strings.Contains(r.log(), "ramp") {
		t.Fatalf("%v, volume %d, log %q", err, r.vol(), r.log())
	}
}

func TestCrossfadeAtVolumeZeroJustSwitches(t *testing.T) {
	r := newRig(t, 0, "playing")
	st, err := r.Do(context.Background(), cross(2, nil))
	if err != nil || st.Volume != 0 || strings.TrimSuffix(r.log(), ",") != "next vol=0" || r.exists("fade-volume") {
		t.Fatalf("%v, log %q", err, r.log())
	}
}

// The way back is the volume heard now, never a stale higher level, and a
// ramp down cannot start by jumping up.
func TestStaleOwedLevelIsNeverRamped(t *testing.T) {
	r := newRig(t, 20, "playing")
	if err := r.setOwed(60, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	st, err := r.Do(context.Background(), cross(2, nil))
	if err != nil || st.Volume != 20 || !strings.HasPrefix(r.log(), "ramp 1 0 from=20") {
		t.Fatalf("%v, volume %d, log %q", err, st.Volume, r.log())
	}
	if strings.Contains(r.log(), "60") || r.unmuteLevel() != 60 || r.exists("fade-volume") {
		t.Errorf("log %q, unmute %d", r.log(), r.unmuteLevel())
	}
}

// The song moved on by itself while the volume came down: that is the skip.
func TestSongThatAdvancedByItselfIsNotSkippedAgain(t *testing.T) {
	r := newRig(t, 40, "playing")
	r.put("advance_in_ramp", "")
	st, err := r.Do(context.Background(), cross(2, nil))
	if err != nil || strings.Contains(r.log(), "next") || st.Volume != 40 || trackID(st) != "00000000000000A5" {
		t.Fatalf("%v, log %q", err, r.log())
	}
}

// The player stopped while the volume came down: nothing is chosen, and with
// nothing playing the volume settles back.
func TestCrossfadeDoesNotChooseMusicWhenPlayerStopped(t *testing.T) {
	r := newRig(t, 40, "playing")
	r.put("stop_in_ramp", "")
	_, err := r.Do(context.Background(), cross(2, nil))
	if code(err) != "not_playing" || strings.Contains(r.log(), "next") || r.vol() != 40 || r.get("st") != "stopped" {
		t.Fatalf("%v, volume %d, log %q", err, r.vol(), r.log())
	}
}

func TestSwitchThatLeavesNothingPlayingRestoresTheVolume(t *testing.T) {
	old := switchConfirm
	switchConfirm = 600 * time.Millisecond
	defer func() { switchConfirm = old }()
	for _, flag := range []string{"endoflist", "endpaused"} {
		r := newRig(t, 40, "playing")
		r.put(flag, "")
		_, err := r.Do(context.Background(), cross(2, nil))
		if code(err) != "not_confirmed" || r.vol() != 40 || r.exists("fade-volume") {
			t.Errorf("%s: %v, volume %d", flag, err, r.vol())
		}
		if strings.Contains(r.log(), "play") {
			t.Errorf("%s: nothing may be started: %q", flag, r.log())
		}
	}
}

// The old song is still playing at volume 0: it stays silent, nothing is
// raised, and one Unmute brings the old level back.
func TestFailedSwitchWithASongPlayingStaysSilentAndKeepsTheLevel(t *testing.T) {
	old := switchConfirm
	switchConfirm = 600 * time.Millisecond
	defer func() { switchConfirm = old }()
	for _, flag := range []string{"switchfail", "noadvance"} {
		r := newRig(t, 40, "playing")
		r.put(flag, "")
		_, err := r.Do(context.Background(), cross(2, nil))
		if err == nil || r.vol() != 0 || r.get("st") != "playing" || r.exists("fade-volume") || r.owedLevel() != 0 {
			t.Fatalf("%s: %v, volume %d", flag, err, r.vol())
		}
		if strings.Count(r.log(), "ramp") != 1 {
			t.Errorf("%s: no ramp up after a failed switch: %q", flag, r.log())
		}
		if _, err := do(r, "unmute", nil); err != nil || r.vol() != 40 {
			t.Errorf("%s: unmute: %v, volume %d", flag, err, r.vol())
		}
	}
}

func TestFailedRampsLeaveTheVolumeAlone(t *testing.T) {
	r := newRig(t, 40, "playing")
	r.put("rampfail", "")
	_, err := r.Do(context.Background(), cross(2, nil))
	if code(err) != "script_error" || r.vol() != 40 || strings.Contains(r.log(), "next") || r.unmuteLevel() != 40 {
		t.Fatalf("first ramp: %v, volume %d, log %q", err, r.vol(), r.log())
	}

	r = newRig(t, 40, "playing")
	r.put("rampfail_up", "")
	_, err = r.Do(context.Background(), cross(2, nil))
	if code(err) != "script_error" || r.vol() != 0 || r.unmuteLevel() != 40 || r.exists("fade-volume") {
		t.Fatalf("second ramp: %v, volume %d", err, r.vol())
	}
}

// cutPhase starts a crossfade whose ramp to `to` is slow, and cancels it there.
func (r *rig) cutPhase(t *testing.T, to string, extra map[string]any) {
	t.Helper()
	r.put("rampsleep."+to, "30")
	ctx, cancel := context.WithCancelCause(context.Background())
	done := make(chan error, 1)
	go func() { _, err := r.Do(ctx, cross(2, extra)); done <- err }()
	marker := "ramp 1 " + to
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(r.log(), marker) {
		if time.Now().After(deadline) {
			t.Fatal("the phase never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond) // the fake has set its half-way volume
	cancel(ErrPreempted)
	if err := <-done; code(err) != "canceled" {
		t.Fatalf("cut-short crossfade: %v", err)
	}
	if r.owedLevel() != 40 || !r.exists("fade-volume") {
		t.Fatalf("owed %d, file %v", r.owedLevel(), r.exists("fade-volume"))
	}
	r.put("rampsleep."+to, "0")
}

func TestCrossfadeCutShortInEitherRampThenPauseRestoresTheVolume(t *testing.T) {
	for _, to := range []string{"0", "40"} {
		r := newRig(t, 40, "playing")
		r.cutPhase(t, to, nil)
		if r.vol() == 40 {
			t.Fatalf("ramp to %s: volume should be part way", to)
		}
		if _, err := do(r, "pause", nil); err != nil || r.vol() != 40 || r.exists("fade-volume") {
			t.Errorf("ramp to %s: %v, volume %d", to, err, r.vol())
		}
	}
}

func TestCrossfadeCutShortThenPlayNeverRaisesAndKeepsTheLevel(t *testing.T) {
	for _, to := range []string{"0", "40"} {
		r := newRig(t, 40, "playing")
		r.cutPhase(t, to, nil)
		partway := r.vol()
		if _, err := do(r, "play", nil); err != nil {
			t.Fatal(err)
		}
		if r.vol() != partway || strings.Count(r.log(), "volume") != 0 || r.owedLevel() != 0 || r.exists("fade-volume") {
			t.Errorf("ramp to %s: volume %d (was %d), log %q", to, r.vol(), partway, r.log())
		}
		if r.unmuteLevel() != 40 {
			t.Errorf("ramp to %s: unmute level %d", to, r.unmuteLevel())
		}
		if _, err := do(r, "unmute", nil); err != nil {
			t.Fatal(err)
		}
		if partway > 0 && r.vol() != partway {
			t.Errorf("unmute on an audible volume must leave it: %d", r.vol())
		}
	}
}

func TestCrossfadeCutShortThenMuteThenUnmuteReturnsToTheStartLevel(t *testing.T) {
	r := newRig(t, 40, "playing")
	r.cutPhase(t, "0", nil)
	if _, err := do(r, "mute", nil); err != nil || r.vol() != 0 {
		t.Fatalf("mute: %v, volume %d", err, r.vol())
	}
	if _, err := do(r, "unmute", nil); err != nil || r.vol() != 40 {
		t.Fatalf("unmute: %v, volume %d", err, r.vol())
	}
}

// `until` follows the phase: during the fade-up it is a few seconds ahead, not
// the whole command's worth.
func TestFileUntilIsRewrittenPerPhase(t *testing.T) {
	r := newRig(t, 40, "playing")
	r.cutPhase(t, "0", nil)
	var f savedFade
	_ = json.Unmarshal([]byte(r.get("fade-volume")), &f)
	first := time.Until(f.Until)
	r = newRig(t, 40, "playing")
	r.cutPhase(t, "40", nil)
	_ = json.Unmarshal([]byte(r.get("fade-volume")), &f)
	second := time.Until(f.Until)
	if second >= first || second > 10*time.Second {
		t.Errorf("until in the first phase %v, in the fade-up %v", first, second)
	}
}

// The same rule holds for a plain fade_out: a dropped debt is the Unmute level.
func TestDroppedFadeOutDebtBecomesTheUnmuteLevel(t *testing.T) {
	r := newRig(t, 40, "playing")
	r.cutShort(t)
	if _, err := do(r, "play", nil); err != nil || r.vol() != 20 || r.unmuteLevel() != 40 {
		t.Fatalf("%v, volume %d, unmute %d", err, r.vol(), r.unmuteLevel())
	}
}

func TestRestoreOnStartWithASongPlayingKeepsTheLevelForUnmute(t *testing.T) {
	r := newRig(t, 10, "playing")
	saved(r, 40, time.Minute, -time.Minute)
	r.RestoreOnStart(context.Background())
	if r.vol() != 10 || r.unmuteLevel() != 40 {
		t.Errorf("volume %d, unmute %d", r.vol(), r.unmuteLevel())
	}
}

func TestRestartedNeedsProofForATarget(t *testing.T) {
	cur := &State{Playlist: &Playlist{ID: listB}, Track: &Track{ID: "x"}, Position: 100}
	same := &State{Playlist: &Playlist{ID: listB}, Track: &Track{ID: "x"}, Position: 101}
	other := &State{Playlist: &Playlist{ID: listB}, Track: &Track{ID: "y"}, Position: 2}
	back := &State{Playlist: &Playlist{ID: listB}, Track: &Track{ID: "x"}, Position: 1}
	if restarted("playlist", cur, same) || !restarted("playlist", cur, other) || !restarted("playlist", cur, back) {
		t.Error("playlist restart proof is wrong")
	}
	if restarted("track", cur, same) || !restarted("track", cur, back) || !restarted("", cur, same) {
		t.Error("track restart proof is wrong")
	}
}
