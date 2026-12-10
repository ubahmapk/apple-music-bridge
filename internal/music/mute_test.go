package music

import (
	"slices"
	"testing"
)

// mute and unmute take no arguments and are checked like the other plain commands.
func TestMuteCommandsAreAccepted(t *testing.T) {
	for _, name := range []string{"mute", "unmute"} {
		got, err := scriptArgs(Command{Name: name})
		if err != nil || len(got) != 1 || got[0] != name {
			t.Fatalf("%s: %v %v", name, got, err)
		}
	}
}

// Mute is confirmed when the volume is 0, and unmute when it is above 0.
func TestMuteIsConfirmedByTheVolume(t *testing.T) {
	mute, unmute := Command{Name: "mute"}, Command{Name: "unmute"}
	if !confirmed(mute, &State{Volume: 30}, &State{Volume: 0}) || confirmed(mute, &State{Volume: 30}, &State{Volume: 30}) {
		t.Error("mute confirmation is wrong")
	}
	if !confirmed(unmute, &State{Volume: 0}, &State{Volume: 30}) || confirmed(unmute, &State{Volume: 0}, &State{Volume: 0}) {
		t.Error("unmute confirmation is wrong")
	}
}

// Mute remembers the level and unmute puts it back; with nothing remembered it uses the default.
func TestUnmuteRestoresTheLevelBeforeMute(t *testing.T) {
	m := New("osascript")
	mute, unmute := Command{Name: "mute"}, Command{Name: "unmute"}

	if got := m.muteArgs(unmute, &State{Volume: 0}, nil); !slices.Equal(got, []string{"volume", "30"}) {
		t.Errorf("unmute with nothing remembered: %v", got)
	}
	if got := m.muteArgs(mute, &State{Volume: 42}, nil); !slices.Equal(got, []string{"volume", "0"}) {
		t.Errorf("mute: %v", got)
	}
	if got := m.muteArgs(mute, &State{Volume: 0}, nil); !slices.Equal(got, []string{"volume", "0"}) {
		t.Errorf("mute when already silent: %v", got)
	}
	if got := m.muteArgs(unmute, &State{Volume: 0}, nil); !slices.Equal(got, []string{"volume", "42"}) {
		t.Errorf("unmute should restore 42, and muting twice must not lose it: %v", got)
	}
	if got := m.muteArgs(unmute, &State{Volume: 55}, nil); !slices.Equal(got, []string{"volume", "55"}) {
		t.Errorf("unmute when already audible must keep the volume: %v", got)
	}
}
