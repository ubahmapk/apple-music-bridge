package music

import "testing"

func TestConfirmWindow(t *testing.T) {
	empty := &State{State: "stopped"}
	paused := &State{State: "paused", Track: &Track{ID: "A"}}
	stoppedWithTrack := &State{State: "stopped", Track: &Track{ID: "A"}}

	for _, name := range []string{"play", "toggle", "next", "previous"} {
		if got := confirmWindow(Command{Name: name}, empty); got != emptyConfirmFor {
			t.Errorf("%s with nothing loaded waits %v", name, got)
		}
		if got := confirmWindow(Command{Name: name}, paused); got != confirmFor {
			t.Errorf("%s with a track loaded waits %v", name, got)
		}
	}
	// A track that is loaded but stopped, an unknown state, and other commands keep the full window.
	if got := confirmWindow(Command{Name: "play"}, stoppedWithTrack); got != confirmFor {
		t.Errorf("play on a stopped track waits %v", got)
	}
	if got := confirmWindow(Command{Name: "play"}, nil); got != confirmFor {
		t.Errorf("play with unknown state waits %v", got)
	}
	for _, name := range []string{"pause", "clear", "volume", "seek", "play_playlist", "play_track", "open"} {
		if got := confirmWindow(Command{Name: name}, empty); got != confirmFor {
			t.Errorf("%s with nothing loaded waits %v", name, got)
		}
	}
	if emptyConfirmFor >= confirmFor {
		t.Error("the short window is not shorter")
	}
}
