package tray

import (
	"fmt"
	"net"
	"strings"

	"github.com/ubahmapk/apple-music-bridge/internal/config"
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

// thisMac is the menu's name for the loopback choice.
const thisMac = "This Mac only"

// choice is one entry in the list of addresses to listen on.
type choice struct {
	label string // shown in the list
	addr  string // host:port to listen on
}

// choices lists this Mac only, then each network address of this Mac. The port
// is kept as it is.
func choices(ifaces []config.Iface, port string) []choice {
	out := []choice{{thisMac + " (127.0.0.1)", net.JoinHostPort("127.0.0.1", port)}}
	for _, i := range ifaces {
		out = append(out, choice{fmt.Sprintf("%s (%s)", i.Addr, i.Name), net.JoinHostPort(i.Addr.String(), port)})
	}
	return out
}

// listeningLine says where the bridge is serving, and where it was asked to.
func listeningLine(live, saved string) string {
	if live == saved {
		return shorten("Listening on: "+live, 60)
	}
	return shorten("Listening on: "+live+" (saved: "+saved+")", 60)
}

// describe picks the one line the operator most needs to see. listenProblem is
// why the saved address could not be used, if it could not.
func describe(snap server.Snapshot, settingsErr error, listenProblem string) view {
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
	case listenProblem != "":
		v.status, v.problem = shorten("Problem: "+listenProblem, 80), true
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
