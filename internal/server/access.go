package server

import (
	"mime"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"

	"github.com/ubahmapk/apple-music-bridge/internal/music"
)

// Header must be present on every request. A web page cannot add it without a
// preflight, which is refused.
const Header = "X-Music-Bridge"

func peerAddr(r *http.Request) (netip.Addr, bool) {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	return ap.Addr().Unmap().WithZone(""), true
}

// hostOK accepts only names that mean this Mac, which blocks DNS rebinding.
// extra holds the DNS names the owner has added in the settings.
func hostOK(host, listenPort string, extra []string) bool {
	name, port, err := net.SplitHostPort(host)
	if err != nil || port != listenPort {
		return false
	}
	name = strings.ToLower(name)
	if name == "localhost" || slices.Contains(extra, name) {
		return true
	}
	if own, err := os.Hostname(); err == nil {
		if name == strings.TrimSuffix(strings.ToLower(own), ".local")+".local" {
			return true
		}
	}
	addr, err := netip.ParseAddr(name)
	if err != nil {
		return false
	}
	addr = addr.Unmap().WithZone("")
	if addr.IsLoopback() {
		return true
	}
	// Read live, so an address change does not need a restart.
	ifaces, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range ifaces {
		if prefix, err := netip.ParsePrefix(a.String()); err == nil && prefix.Addr().Unmap() == addr {
			return true
		}
	}
	return false
}

func refuse(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, result{Error: &music.Error{Code: code, Message: message}})
}

// guard runs before routing, so it also covers unknown paths and methods.
// X-Forwarded-For is deliberately ignored.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, ok := peerAddr(r)
		if !ok || !s.store.Get().Allows(peer) {
			s.noteRefused(peer)
			refuse(w, http.StatusForbidden, "address_not_allowed", peer.String())
			return
		}
		_, listenPort, _ := net.SplitHostPort(s.listen)
		switch {
		case r.Method == http.MethodOptions:
			refuse(w, http.StatusMethodNotAllowed, "forbidden", "preflight requests are not accepted")
		case len(r.Header.Values("Origin")) > 0:
			refuse(w, http.StatusForbidden, "forbidden", "browser requests are not accepted")
		case r.Header.Get(Header) == "":
			refuse(w, http.StatusForbidden, "forbidden", "missing "+Header+" header")
		case !hostOK(r.Host, listenPort, s.store.Get().Hosts):
			refuse(w, http.StatusForbidden, "forbidden", "unexpected Host header: "+r.Host+" (add the name to hosts in the settings)")
		case r.Method == http.MethodPost && !isJSON(r):
			refuse(w, http.StatusUnsupportedMediaType, "bad_args", "Content-Type must be application/json")
		default:
			next.ServeHTTP(w, r)
		}
	})
}

func isJSON(r *http.Request) bool {
	t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && t == "application/json"
}
