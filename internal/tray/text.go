package tray

import (
	"fmt"
	"strings"

	"github.com/ubahmapk/apple-music-bridge/internal/server"
)

// view is what the menu shows.
type view struct {
	status  string
	playing string
	problem bool
}

func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// describe picks the one line the operator most needs to see.
func describe(snap server.Snapshot, settingsErr error) view {
	v := view{playing: "Nothing playing"}
	if st := snap.State; st != nil && st.Track != nil {
		word := st.State
		if word != "" {
			word = strings.ToUpper(word[:1]) + word[1:]
		}
		v.playing = shorten(fmt.Sprintf("%s: %s, %s", word, st.Track.Name, st.Track.Artist), 60)
	}
	switch {
	case settingsErr != nil:
		v.status, v.problem = shorten("Settings file ignored: "+settingsErr.Error(), 80), true
	case snap.Health.Error != nil:
		v.status, v.problem = shorten("Problem: "+snap.Health.Message, 80), true
	case !snap.Health.Control:
		v.status = "Remote control is off"
	case snap.Streams > 0:
		v.status = fmt.Sprintf("Listening, %d connected", snap.Streams)
	default:
		v.status = "Listening, nothing connected"
	}
	return v
}
