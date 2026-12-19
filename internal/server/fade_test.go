package server

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ubahmapk/apple-music-bridge/internal/music"
)

func fadeBody(seconds int, extra string) string {
	return `{"id":"f1","name":"fade_out","args":{"seconds":` + strconv.Itoa(seconds) + `}` + extra + `}`
}

func (l *lab) set(t *testing.T, name, v string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(l.dir, name), []byte(v), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (l *lab) vol() string {
	b, _ := os.ReadFile(filepath.Join(l.dir, "vol"))
	return strings.TrimSpace(string(b))
}

// waitVol waits for the fake script to write its half-faded level: it logs the
// command first and writes the level a moment later, and a shutdown between the
// two would leave the old level.
func (l *lab) waitVol(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for l.vol() != want {
		if time.Now().After(deadline) {
			t.Fatalf("volume %s, want %s", l.vol(), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestFadeOutIsNeverUrgent(t *testing.T) {
	c := music.Command{Name: "fade_out", Urgent: true}
	if isUrgent(c) {
		t.Fatal("an urgent fade could not be cancelled by pause")
	}
	if !isUrgent(music.Command{Name: "pause"}) || !isUrgent(music.Command{Name: "volume", Urgent: true}) {
		t.Fatal("pause and flagged commands must stay urgent")
	}
}

func TestFadeOutAnswersWhenFinished(t *testing.T) {
	l := newLab(t)
	l.set(t, "st", "playing")
	l.set(t, "vol", "40")
	res := l.ask(fadeBody(2, ""))
	if !res.OK || res.State == nil || res.State.State != "stopped" || res.State.Volume != 40 {
		t.Fatalf("%+v %+v", res.Error, res.State)
	}
}

func TestFadeOutRefusedWhenNotPlaying(t *testing.T) {
	l := newLab(t)
	res := l.ask(fadeBody(2, ""))
	if res.OK || res.Error == nil || res.Code != "not_playing" {
		t.Fatalf("%+v", res)
	}
	if got := l.log(); len(got) != 0 {
		t.Errorf("nothing may run: %v", got)
	}
}

// pause cancels a fade even when the request says urgent for the fade, runs
// first, and the volume then goes back: the old song never jumps to full.
func TestPauseCancelsAFadeAndTheVolumeComesBack(t *testing.T) {
	l := newLab(t)
	l.set(t, "st", "playing")
	l.set(t, "vol", "40")
	l.set(t, "fadesleep", "30")
	fade := l.askAsync(fadeBody(9, `,"urgent":true`))
	l.waitLog(t, 1)
	start := time.Now()
	ack := l.ask(`{"id":"p1","name":"pause"}`)
	if ack.Error == nil || ack.Code != "queued" {
		t.Fatalf("pause: %+v", ack)
	}
	if got := l.results(t, 1)["p1"]; !got.OK {
		t.Fatalf("pause result: %+v", got.Error)
	}
	if time.Since(start) > 8*time.Second {
		t.Errorf("pause waited %v", time.Since(start))
	}
	res := <-fade
	if res.OK || res.Error == nil || res.Code != "canceled" {
		t.Fatalf("the fade: %+v", res)
	}
	if l.vol() != "40" {
		t.Errorf("volume %s, want 40 back after the pause", l.vol())
	}
	if got := strings.Join(l.log(), " "); !strings.Contains(got, "pause") || strings.Index(got, "pause") > strings.Index(got, "volume") {
		t.Errorf("the volume must come back after the pause: %q", got)
	}
}

// Shut down mid-fade with the half-faded song still playing: nothing is raised.
func TestShutdownMidFadeNeverRaisesAPlayingSong(t *testing.T) {
	l := newLab(t)
	l.set(t, "st", "playing")
	l.set(t, "vol", "40")
	l.set(t, "fadesleep", "30")
	fade := l.askAsync(fadeBody(9, ""))
	l.waitLog(t, 1)
	l.waitVol(t, "20")
	l.Close()
	if res := <-fade; res.OK {
		t.Fatalf("%+v", res)
	}
	if l.vol() != "20" || strings.Contains(strings.Join(l.log(), " "), "volume") {
		t.Errorf("volume %s, log %v", l.vol(), l.log())
	}
}

func TestSecondWaitingFadeIsADuplicate(t *testing.T) {
	l := newLab(t)
	l.slow(t, "20", "2")
	run := l.askAsync(volume(20, ""))
	l.waitLog(t, 1)
	first := l.ask(fadeBody(2, ""))
	second := l.ask(`{"id":"f2","name":"fade_out","args":{"seconds":2}}`)
	if first.Error == nil || first.Code != "queued" {
		t.Fatalf("first: %+v", first)
	}
	if second.Error == nil || second.Code != "duplicate" {
		t.Fatalf("second: %+v", second)
	}
	<-run
}
