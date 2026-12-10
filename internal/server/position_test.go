package server

import (
	"math"
	"net/netip"
	"testing"
	"time"

	"github.com/ubahmapk/apple-music-bridge/internal/music"
)

// Progress during normal playback is never re-sent, so a client that connects
// mid-song must be given the position as it is now.
func TestNewSubscriberGetsCurrentPosition(t *testing.T) {
	cases := map[string]struct {
		state string
		ago   time.Duration
		want  float64
	}{
		"playing":          {"playing", 30 * time.Second, 40},
		"paused":           {"paused", 30 * time.Second, 10},
		"past the end":     {"playing", time.Hour, 200},
		"just now playing": {"playing", 0, 10},
	}
	for name, c := range cases {
		s, _, _ := setup(t)
		s.observe(&music.State{State: c.state, Position: 10, Track: &music.Track{Duration: 200}}, nil)
		s.seenAt = time.Now().Add(-c.ago)

		_, first := s.subscribe(netip.MustParseAddr("127.0.0.1"))
		st, ok := first[1].data.(*music.State)
		if !ok {
			t.Fatalf("%s: first[1] is %T, want *music.State", name, first[1].data)
		}
		got := st.Position
		if math.Abs(got-c.want) > 0.5 {
			t.Errorf("%s: new stream got position %.1f, want %.1f", name, got, c.want)
		}
		if shown := s.Snapshot().State.Position; math.Abs(shown-c.want) > 0.5 {
			t.Errorf("%s: snapshot position %.1f, want %.1f", name, shown, c.want)
		}
		if s.state.Position != 10 {
			t.Errorf("%s: the stored baseline moved to %.1f", name, s.state.Position)
		}
	}
}
