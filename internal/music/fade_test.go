package music

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// rig is a fake osascript with a volume and a player state. fade_out drops the
// volume to 20 at once, which is "mid-fade", and ends stopped at 0 after the
// number of seconds in the file fadesleep. Files in dir switch behaviours:
// failfade makes the fade script fail, down makes Music "not running".
type rig struct {
	*Music
	dir  string
	file string
}

func newRig(t *testing.T, vol int, state string) *rig {
	t.Helper()
	dir := t.TempDir()
	r := &rig{dir: dir, file: filepath.Join(dir, "fade-volume")}
	r.put("vol", strconv.Itoa(vol))
	r.put("st", state)
	r.put("log", "")
	r.put("tr", "00000000000000A1")
	r.put("pl", "00000000000000B1")
	r.put("pos", "100")
	body := `#!/bin/sh
cat >/dev/null
d='` + dir + `'
ok() { echo '{"ok":true,"data":{}}'; }
case "$4" in
status)
  if [ -f $d/down ]; then echo '{"ok":false,"error_code":"not_running","message":"Music is not running"}'; exit 0; fi
  printf '{"ok":true,"data":{"state":"%s","volume":%s,"position":%s,"track":{"id":"%s","name":"t","artist":"a","album":"b"},"playlist":{"id":"%s","name":"p"}}}\n' "$(cat $d/st)" "$(cat $d/vol)" "$(cat $d/pos)" "$(cat $d/tr)" "$(cat $d/pl)" ;;
volume) echo "volume $5" >>$d/log; echo "$5" >$d/vol; ok ;;
fade_out)
  echo "fade_out $5" >>$d/log
  if [ -f $d/fade-volume ]; then echo "file-present $(stat -f %Lp $d/fade-volume)" >>$d/log; fi
  if [ -f $d/failfade ]; then echo oops >&2; exit 1; fi
  echo 20 >$d/vol
  sleep "$(cat $d/fadesleep 2>/dev/null || echo 0)"
  echo 0 >$d/vol; echo stopped >$d/st; ok ;;
ramp)
  echo "ramp $5 $6 from=$(cat $d/vol)" >>$d/log
  if [ -f $d/rampfail ]; then echo oops >&2; exit 1; fi
  if [ -f $d/rampfail_up ] && [ "$6" != 0 ]; then echo oops >&2; exit 1; fi
  cur=$(cat $d/vol)
  if [ -f $d/advance_in_ramp ] && [ "$6" = 0 ]; then echo 00000000000000A5 >$d/tr; echo 0 >$d/pos; fi
  if [ -f $d/stop_in_ramp ] && [ "$6" = 0 ]; then echo stopped >$d/st; fi
  echo $(( (cur + $6) / 2 )) >$d/vol
  sleep "$(cat $d/rampsleep.$6 2>/dev/null || echo 0)"
  echo "$6" >$d/vol; ok ;;
exists)
  echo "exists $5 $6" >>$d/log
  if [ -f $d/missing ]; then echo '{"ok":false,"error_code":"not_found","message":"gone"}'; exit 0; fi
  ok ;;
next)
  echo "next vol=$(cat $d/vol)" >>$d/log
  if [ -f $d/switchfail ]; then echo oops >&2; exit 1; fi
  if [ -f $d/endoflist ]; then echo stopped >$d/st; ok; exit 0; fi
  if [ -f $d/endpaused ]; then echo paused >$d/st; echo 00000000000000A9 >$d/tr; ok; exit 0; fi
  if [ ! -f $d/noadvance ]; then echo 00000000000000A2 >$d/tr; echo 0 >$d/pos; fi
  ok ;;
play_track)
  echo "play_track $5 vol=$(cat $d/vol)" >>$d/log
  if [ -f $d/switchfail ]; then echo oops >&2; exit 1; fi
  echo "$5" >$d/tr; echo playing >$d/st; echo 0 >$d/pos; ok ;;
play_playlist)
  echo "play_playlist $5 vol=$(cat $d/vol)" >>$d/log
  if [ -f $d/switchfail ]; then echo oops >&2; exit 1; fi
  echo "$5" >$d/pl; echo 00000000000000A7 >$d/tr; echo playing >$d/st; echo 0 >$d/pos; ok ;;
pause) echo pause >>$d/log; echo paused >$d/st; ok ;;
clear) echo clear >>$d/log; echo stopped >$d/st; ok ;;
play) echo "$4" >>$d/log; echo playing >$d/st; ok ;;
toggle) echo toggle >>$d/log; echo paused >$d/st; ok ;;
*) echo "$4" >>$d/log; ok ;;
esac
`
	bin := filepath.Join(dir, "osascript")
	if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	r.Music = New(bin)
	r.SetFadeFile(r.file)
	return r
}

func (r *rig) put(name, v string) {
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(v), 0o600); err != nil {
		panic(err)
	}
}

func (r *rig) get(name string) string {
	b, _ := os.ReadFile(filepath.Join(r.dir, name))
	return strings.TrimSpace(string(b))
}

func (r *rig) vol() int { n, _ := strconv.Atoi(r.get("vol")); return n }

func (r *rig) log() string { return strings.ReplaceAll(r.get("log"), "\n", ",") }

func (r *rig) exists(name string) bool {
	_, err := os.Stat(filepath.Join(r.dir, name))
	return err == nil
}

func fadeCmd(seconds float64) Command {
	return Command{Name: "fade_out", Args: map[string]any{"seconds": seconds}}
}

func do(r *rig, name string, args map[string]any) (*State, error) {
	return r.Do(context.Background(), Command{Name: name, Args: args})
}

// cutShort starts a slow fade and cancels it the way an urgent command does.
// It returns once the fade is dead; the volume is then left at 20 and 40 is owed.
func (r *rig) cutShort(t *testing.T) {
	t.Helper()
	r.put("fadesleep", "30")
	ctx, cancel := context.WithCancelCause(context.Background())
	done := make(chan error, 1)
	go func() { _, err := r.Do(ctx, fadeCmd(10)); done <- err }()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(r.log(), "fade_out") || r.vol() != 20 {
		if time.Now().After(deadline) {
			t.Fatal("the fade never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel(ErrPreempted)
	if err := <-done; code(err) != "canceled" {
		t.Fatalf("cut-short fade: %v", err)
	}
	if r.vol() != 20 || r.owedLevel() != 40 || !r.exists("fade-volume") {
		t.Fatalf("after the cut: volume %d, owed %d, file %v", r.vol(), r.owedLevel(), r.exists("fade-volume"))
	}
	r.put("fadesleep", "0")
}

func TestFadeOutBounds(t *testing.T) {
	for _, args := range []map[string]any{nil, {}, {"seconds": 0.0}, {"seconds": 31.0}, {"seconds": "5"}} {
		if err := Validate(Command{Name: "fade_out", Args: args}); code(err) != "bad_args" {
			t.Errorf("%v: %v", args, err)
		}
	}
	for _, s := range []float64{1, 5, 30} {
		if err := Validate(fadeCmd(s)); err != nil {
			t.Errorf("%g: %v", s, err)
		}
	}
}

func TestFadeOutNeedsAPlayingSong(t *testing.T) {
	for _, state := range []string{"paused", "stopped"} {
		r := newRig(t, 40, state)
		_, err := r.Do(context.Background(), fadeCmd(2))
		if code(err) != "not_playing" || r.log() != "" || r.exists("fade-volume") {
			t.Errorf("%s: %v, log %q", state, err, r.log())
		}
	}
}

func TestFadeOutReportsAStatusFailure(t *testing.T) {
	r := newRig(t, 40, "playing")
	r.put("down", "")
	_, err := r.Do(context.Background(), fadeCmd(2))
	if code(err) != "not_running" || r.log() != "" {
		t.Fatalf("%v, log %q", err, r.log())
	}
}

func TestCleanFadeStopsAndRestoresTheVolume(t *testing.T) {
	r := newRig(t, 40, "playing")
	st, err := r.Do(context.Background(), fadeCmd(2))
	if err != nil || st.State != "stopped" || st.Volume != 40 {
		t.Fatalf("%v %+v", err, st)
	}
	if r.exists("fade-volume") || r.owedLevel() != 0 {
		t.Error("the owed volume was not cleared")
	}
	// The file is there, private, before the script starts, and the volume goes back last.
	if got := r.log(); got != "fade_out 2,file-present 600,volume 40," && got != "fade_out 2,file-present 600,volume 40" {
		t.Errorf("log: %q", got)
	}
}

func TestFadeFileHoldsTheLevel(t *testing.T) {
	r := newRig(t, 40, "playing")
	r.put("fadesleep", "30")
	ctx, cancel := context.WithCancelCause(context.Background())
	go func() { _, _ = r.Do(ctx, fadeCmd(10)) }()
	deadline := time.Now().Add(5 * time.Second)
	for !r.exists("fade-volume") || r.vol() != 20 {
		if time.Now().After(deadline) {
			t.Fatal("no file")
		}
		time.Sleep(10 * time.Millisecond)
	}
	var f savedFade
	if err := json.Unmarshal([]byte(r.get("fade-volume")), &f); err != nil || f.Level != 40 || !f.Until.After(time.Now().Add(10*time.Second)) {
		t.Errorf("%v %+v", err, f)
	}
	cancel(ErrPreempted)
}

// Cancelled by something that leaves nothing playing: the volume goes back, after it.
func TestFadeCutShortByPauseClearAndToggleRestoresAfterwards(t *testing.T) {
	for _, name := range []string{"pause", "clear", "toggle"} {
		r := newRig(t, 40, "playing")
		r.cutShort(t)
		st, err := do(r, name, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if r.vol() != 40 || st.Volume != 40 || r.exists("fade-volume") || r.owedLevel() != 0 {
			t.Errorf("%s: volume %d, state %+v", name, r.vol(), st)
		}
		if !strings.HasSuffix(r.log(), name+",volume 40") {
			t.Errorf("%s: the volume must come back after it: %q", name, r.log())
		}
	}
}

// A song is playing afterwards: the debt is dropped and the volume is never raised.
func TestFadeCutShortByPlayLeavesTheVolumeAlone(t *testing.T) {
	for _, name := range []string{"play"} {
		r := newRig(t, 40, "playing")
		r.cutShort(t)
		if _, err := do(r, name, nil); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if r.vol() != 20 || r.exists("fade-volume") || r.owedLevel() != 0 || strings.Contains(r.log(), "volume") {
			t.Errorf("%s: volume %d, owed %d, log %q", name, r.vol(), r.owedLevel(), r.log())
		}
	}
}

func TestFadeCutShortThenMuteThenUnmuteReturnsToTheLevelBeforeTheFade(t *testing.T) {
	r := newRig(t, 40, "playing")
	r.cutShort(t)
	if _, err := do(r, "mute", nil); err != nil || r.vol() != 0 {
		t.Fatalf("mute: %v, volume %d", err, r.vol())
	}
	if r.exists("fade-volume") || r.owedLevel() != 0 {
		t.Error("mute should have consumed the debt")
	}
	if _, err := do(r, "unmute", nil); err != nil || r.vol() != 40 {
		t.Fatalf("unmute: %v, volume %d", err, r.vol())
	}
}

func TestFadeCutShortThenUnmuteAloneAsksForTheOldLevel(t *testing.T) {
	r := newRig(t, 40, "playing")
	r.cutShort(t)
	if _, err := do(r, "unmute", nil); err != nil || r.vol() != 40 || r.owedLevel() != 0 {
		t.Fatalf("%v, volume %d", err, r.vol())
	}
}

func TestFadeCutShortThenVolumeDiscardsTheDebt(t *testing.T) {
	r := newRig(t, 40, "playing")
	r.cutShort(t)
	if _, err := do(r, "volume", map[string]any{"level": 33.0}); err != nil || r.vol() != 33 || r.owedLevel() != 0 || r.exists("fade-volume") {
		t.Fatalf("%v, volume %d, owed %d", err, r.vol(), r.owedLevel())
	}
	if strings.Count(r.log(), "volume") != 1 {
		t.Errorf("only the asked-for volume may be set: %q", r.log())
	}
}

// The script fails with the song still playing: nothing is raised, and the error shows.
func TestFailedFadeLeavesTheVolumeAlone(t *testing.T) {
	r := newRig(t, 40, "playing")
	r.put("failfade", "")
	_, err := r.Do(context.Background(), fadeCmd(2))
	if code(err) != "script_error" || r.vol() != 40 || strings.Contains(r.log(), "volume") || r.exists("fade-volume") || r.owedLevel() != 0 {
		t.Fatalf("%v, volume %d, log %q", err, r.vol(), r.log())
	}
}

// Shutdown: whoever ends the queue settles the debt, only if nothing plays.
func TestSettleRestoresOnlyWhenNothingPlays(t *testing.T) {
	r := newRig(t, 40, "playing")
	r.cutShort(t)
	r.put("st", "paused")
	r.Settle(context.Background())
	if r.vol() != 40 || r.exists("fade-volume") {
		t.Errorf("paused: volume %d", r.vol())
	}

	r = newRig(t, 40, "playing")
	r.cutShort(t)
	r.Settle(context.Background()) // the half-faded song is still playing
	if r.vol() != 20 || r.exists("fade-volume") || r.owedLevel() != 0 {
		t.Errorf("playing: volume %d, owed %d", r.vol(), r.owedLevel())
	}
}

func saved(r *rig, level int, age, until time.Duration) {
	b, _ := json.Marshal(savedFade{Level: level, At: time.Now().Add(-age), Until: time.Now().Add(until)})
	r.put("fade-volume", string(b))
}

func TestRestoreOnStart(t *testing.T) {
	t.Run("young file, stopped, volume below: restores", func(t *testing.T) {
		r := newRig(t, 0, "stopped")
		saved(r, 40, time.Minute, -time.Minute)
		r.RestoreOnStart(context.Background())
		if r.vol() != 40 || r.exists("fade-volume") {
			t.Errorf("volume %d", r.vol())
		}
	})
	t.Run("a song is playing: file removed, volume untouched", func(t *testing.T) {
		r := newRig(t, 10, "playing")
		saved(r, 40, time.Minute, -time.Minute)
		r.RestoreOnStart(context.Background())
		if r.vol() != 10 || r.exists("fade-volume") || r.log() != "" {
			t.Errorf("volume %d, log %q", r.vol(), r.log())
		}
	})
	t.Run("volume already at the level: nothing set", func(t *testing.T) {
		r := newRig(t, 50, "stopped")
		saved(r, 40, time.Minute, -time.Minute)
		r.RestoreOnStart(context.Background())
		if r.vol() != 50 || r.exists("fade-volume") || r.log() != "" {
			t.Errorf("volume %d, log %q", r.vol(), r.log())
		}
	})
	t.Run("old file is removed unused", func(t *testing.T) {
		r := newRig(t, 0, "stopped")
		saved(r, 40, 11*time.Minute, -10*time.Minute)
		r.RestoreOnStart(context.Background())
		if r.vol() != 0 || r.exists("fade-volume") || r.log() != "" {
			t.Errorf("volume %d, log %q", r.vol(), r.log())
		}
	})
	t.Run("unreadable file is removed", func(t *testing.T) {
		r := newRig(t, 0, "stopped")
		r.put("fade-volume", "{not json")
		r.RestoreOnStart(context.Background())
		if r.vol() != 0 || r.exists("fade-volume") {
			t.Error("not cleaned up")
		}
	})
	t.Run("no file does nothing", func(t *testing.T) {
		r := newRig(t, 0, "stopped")
		r.RestoreOnStart(context.Background())
		if r.log() != "" {
			t.Errorf("log %q", r.log())
		}
	})
	t.Run("Music not running keeps the debt for the first command", func(t *testing.T) {
		r := newRig(t, 0, "stopped")
		r.put("down", "")
		saved(r, 40, time.Minute, -time.Minute)
		r.RestoreOnStart(context.Background())
		if r.owedLevel() != 40 || !r.exists("fade-volume") {
			t.Fatalf("owed %d", r.owedLevel())
		}
		if err := os.Remove(filepath.Join(r.dir, "down")); err != nil {
			t.Fatal(err)
		}
		if _, err := do(r, "clear", nil); err != nil || r.vol() != 40 {
			t.Errorf("%v, volume %d", err, r.vol())
		}
	})
	t.Run("waits for a script that may still be running", func(t *testing.T) {
		r := newRig(t, 0, "stopped")
		saved(r, 40, time.Second, 700*time.Millisecond)
		start := time.Now()
		r.RestoreOnStart(context.Background())
		if time.Since(start) < 600*time.Millisecond || r.vol() != 40 {
			t.Errorf("after %v, volume %d", time.Since(start), r.vol())
		}
	})
}
