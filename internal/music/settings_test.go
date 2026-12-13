package music

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSettingsCommandsBecomeArguments(t *testing.T) {
	for _, tc := range []struct {
		name string
		args map[string]any
		want []string
	}{
		{"shuffle", map[string]any{"on": true}, []string{"shuffle", "true"}},
		{"shuffle", map[string]any{"on": false}, []string{"shuffle", "false"}},
		{"shuffle_mode", map[string]any{"mode": "albums"}, []string{"shuffle_mode", "albums"}},
		{"repeat", map[string]any{"mode": "one"}, []string{"repeat", "one"}},
	} {
		got, err := scriptArgs(Command{Name: tc.name, Args: tc.args})
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s %v: got %v %v", tc.name, tc.args, got, err)
		}
	}
}

func TestBadSettingsAreRefused(t *testing.T) {
	for _, c := range []Command{
		{Name: "shuffle"},
		{Name: "shuffle", Args: map[string]any{"on": "true"}},
		{Name: "shuffle_mode", Args: map[string]any{"mode": "songs; x"}},
		{Name: "repeat", Args: map[string]any{"mode": "songs"}},
		{Name: "repeat"},
	} {
		if _, err := scriptArgs(c); code(err) != "bad_args" {
			t.Errorf("%+v: got %v", c, err)
		}
	}
}

// The fake stores what it was told to set and reports it back.
func TestSettingsAreConfirmedByReadingBack(t *testing.T) {
	dir := t.TempDir()
	for name, value := range map[string]string{"shuffle": "false", "mode": "songs", "repeat": "off"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := fake(t, `cd '`+dir+`' || exit 1
case "$4" in
shuffle) printf %s "$5" >shuffle ;;
shuffle_mode) printf %s "$5" >mode ;;
repeat) printf %s "$5" >repeat ;;
status)
	echo "{\"ok\":true,\"data\":{\"state\":\"stopped\",\"shuffle\":$(cat shuffle),\"shuffle_mode\":\"$(cat mode)\",\"repeat\":\"$(cat repeat)\"}}"
	exit 0 ;;
esac
echo '{"ok":true}'`)
	var s *State
	for _, c := range []Command{
		{Name: "shuffle", Args: map[string]any{"on": true}},
		{Name: "shuffle_mode", Args: map[string]any{"mode": "groupings"}},
		{Name: "repeat", Args: map[string]any{"mode": "all"}},
	} {
		var err error
		if s, err = m.Do(context.Background(), c); err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
	}
	if s.Shuffle == nil || !*s.Shuffle || s.ShuffleMode != "groupings" || s.Repeat != "all" {
		t.Errorf("state %+v", s)
	}
}

// Music that keeps its old value is not reported as a success.
func TestIgnoredSettingIsNotConfirmed(t *testing.T) {
	stuck := `echo '{"ok":true,"data":{"state":"stopped","shuffle":false,"repeat":"off"}}'`
	_, err := fake(t, stuck).Do(context.Background(), Command{Name: "shuffle", Args: map[string]any{"on": true}})
	if got := code(err); got != "not_confirmed" {
		t.Fatalf("got %q", got)
	}
}
