package music

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// player is a fake Music with one loaded song. Next and previous load the song
// named after, or nothing if after is empty, and leaves the player state alone, as a paused
// Music does. It returns the verbs that ran, other than status.
func player(t *testing.T, state, loaded, after string) (*Music, func() []string) {
	t.Helper()
	dir := t.TempDir()
	put := func(name, value string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("state", state)
	put("track", loaded)
	put("after", after)
	put("calls", "")
	m := fake(t, `cd '`+dir+`' || exit 1
[ "$4" = status ] || echo "$4" >>calls
case "$4" in
next|previous) cat after >track ;;
play) printf playing >state ;;
status)
	track=null
	[ -s track ] && track="{\"id\":\"$(cat track)\"}"
	echo "{\"ok\":true,\"data\":{\"state\":\"$(cat state)\",\"track\":$track}}"
	exit 0 ;;
esac
echo '{"ok":true}'`)
	return m, func() []string {
		b, err := os.ReadFile(filepath.Join(dir, "calls"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Fields(string(b))
	}
}

func TestPreviousGoesBackAndPlays(t *testing.T) {
	for name, tc := range map[string]struct {
		state, after, want string
		calls              []string
	}{
		"paused":          {"paused", "B", "", []string{"previous", "play"}},
		"already playing": {"playing", "B", "", []string{"previous"}},
		"no song before":  {"paused", "A", "not_confirmed", []string{"previous"}},
	} {
		t.Run(name, func(t *testing.T) {
			m, calls := player(t, tc.state, "A", tc.after)
			s, err := m.Do(context.Background(), Command{Name: "previous"})
			if got := code(err); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
			if tc.want == "" && (s.State != "playing" || trackID(s) != tc.after) {
				t.Errorf("state %q, song %q", s.State, trackID(s))
			}
			if got := calls(); !slices.Equal(got, tc.calls) {
				t.Errorf("ran %v want %v", got, tc.calls)
			}
		})
	}
}

// After clear nothing is loaded. A skip would make Music load a song, paused,
// which the next skip would then start, so the skip is not sent at all.
func TestSkipAfterClearStaysSilent(t *testing.T) {
	for _, name := range []string{"next", "previous"} {
		for _, state := range []string{"stopped", "paused"} {
			t.Run(name+" "+state, func(t *testing.T) {
				m, calls := player(t, state, "", "B")
				_, err := m.Do(context.Background(), Command{Name: name})
				if got := code(err); got != "not_confirmed" {
					t.Fatalf("got %q", got)
				}
				if got := calls(); len(got) != 0 {
					t.Errorf("ran %v", got)
				}
			})
		}
	}
}

func TestNextMovesAndPlays(t *testing.T) {
	for name, tc := range map[string]struct {
		state, after, want string
		calls              []string
	}{
		"paused":             {"paused", "B", "", []string{"next", "play"}},
		"already playing":    {"playing", "B", "", []string{"next"}},
		"end of the list":    {"paused", "", "not_confirmed", []string{"next"}},
		"the song stayed":    {"paused", "A", "not_confirmed", []string{"next"}},
		"stopped after next": {"stopped", "B", "", []string{"next", "play"}},
	} {
		t.Run(name, func(t *testing.T) {
			m, calls := player(t, tc.state, "A", tc.after)
			s, err := m.Do(context.Background(), Command{Name: "next"})
			if got := code(err); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
			if tc.want == "" && (s.State != "playing" || trackID(s) != tc.after) {
				t.Errorf("state %q, song %q", s.State, trackID(s))
			}
			if got := calls(); !slices.Equal(got, tc.calls) {
				t.Errorf("ran %v want %v", got, tc.calls)
			}
		})
	}
}

// Two skips in a row after clear: the second must not start what the first
// would have loaded.
func TestSecondSkipAfterClearStaysSilent(t *testing.T) {
	m, calls := player(t, "stopped", "", "B")
	for _, name := range []string{"next", "next", "previous"} {
		if _, err := m.Do(context.Background(), Command{Name: name}); code(err) != "not_confirmed" {
			t.Fatalf("%s: got %q", name, code(err))
		}
	}
	if got := calls(); len(got) != 0 {
		t.Errorf("ran %v", got)
	}
}
