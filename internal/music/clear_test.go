package music

import "testing"

// The command that stops playback and unloads the track is called "clear".
func TestClearIsTheUnloadCommand(t *testing.T) {
	got, err := scriptArgs(Command{Name: "clear"})
	if err != nil || len(got) != 1 || got[0] != "clear" {
		t.Fatalf("clear: %v %v", got, err)
	}
	if _, err := scriptArgs(Command{Name: "stop"}); code(err) != "bad_command" {
		t.Error("the old name stop is still accepted")
	}
}

// Clear is confirmed only when Music reports stopped, and not by a song that is merely paused.
func TestClearIsConfirmedByStoppedOnly(t *testing.T) {
	c := Command{Name: "clear"}
	if !confirmed(c, &State{State: "playing"}, &State{State: "stopped"}) {
		t.Error("stopped was not accepted")
	}
	if confirmed(c, &State{State: "playing"}, &State{State: "paused"}) {
		t.Error("paused was accepted as cleared")
	}
}
