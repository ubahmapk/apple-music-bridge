package server

import (
	"strings"
	"testing"
	"time"

	"github.com/ubahmapk/apple-music-bridge/internal/music"
)

func TestCrossfadeIsNeverUrgent(t *testing.T) {
	if isUrgent(music.Command{Name: "crossfade", Urgent: true}) {
		t.Fatal("an urgent crossfade could not be cancelled by pause")
	}
}

// Something waiting behind the longest crossfade is not dropped by the queue's expiry.
func TestLongestCrossfadeFitsInsideTheQueueExpiry(t *testing.T) {
	if got := music.CrossfadeBound(30); got >= waitExpiry {
		t.Fatalf("%v is not inside the %v expiry", got, waitExpiry)
	}
}

func TestPauseCancelsACrossfadeAndTheVolumeComesBack(t *testing.T) {
	l := newLab(t)
	l.set(t, "st", "playing")
	l.set(t, "vol", "40")
	l.set(t, "rampsleep", "30")
	fade := l.askAsync(`{"id":"x1","name":"crossfade","args":{"seconds":2},"urgent":true}`)
	l.waitLog(t, 1)
	ack := l.ask(`{"id":"p1","name":"pause"}`)
	if ack.Error == nil || ack.Code != "queued" {
		t.Fatalf("pause: %+v", ack)
	}
	if got := l.results(t, 1)["p1"]; !got.OK {
		t.Fatalf("pause result: %+v", got.Error)
	}
	if res := <-fade; res.OK || res.Error == nil || res.Code != "canceled" {
		t.Fatalf("the crossfade: %+v", res)
	}
	if l.vol() != "40" {
		t.Errorf("volume %s, want 40 back after the pause", l.vol())
	}
}

// An update asked for while a crossfade runs is refused, and pause still works.
func TestUpdateDuringACrossfadeIsRefusedAndPauseStillWorks(t *testing.T) {
	l := newLab(t)
	allowUpdates(t, l.store)
	starts := 0
	l.SetUpdater(func() (string, error) { starts++; return "0.3.0", nil })
	l.set(t, "st", "playing")
	l.set(t, "vol", "40")
	l.set(t, "rampsleep", "30")
	fade := l.askAsync(`{"id":"x1","name":"crossfade","args":{"seconds":2}}`)
	l.waitLog(t, 1)
	if res := l.ask(`{"name":"update"}`); res.Error == nil || res.Code != "busy" || starts != 0 {
		t.Fatalf("update: %+v, starts %d", res, starts)
	}
	start := time.Now()
	l.ask(`{"id":"p1","name":"pause"}`)
	if got := l.results(t, 1)["p1"]; !got.OK || time.Since(start) > 8*time.Second {
		t.Fatalf("pause: %+v after %v", got.Error, time.Since(start))
	}
	<-fade
	if strings.Contains(l.vol(), "20") {
		t.Errorf("volume left at %s", l.vol())
	}
}
