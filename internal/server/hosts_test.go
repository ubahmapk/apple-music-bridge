package server

import (
	"strings"
	"testing"

	"github.com/ubahmapk/apple-music-bridge/internal/config"
)

// A DNS name works only after the owner lists it, and only on the right port.
func TestExtraHostNames(t *testing.T) {
	s, store, runs := setup(t)
	q := good()
	q.host = "studio.example.org:8765"
	status, res := send(s, q)
	if status != 403 || res.Code != "forbidden" || !strings.Contains(res.Message, "studio.example.org:8765") {
		t.Fatalf("before listing: %d %+v", status, res.Error)
	}
	if err := store.Update(func(c *config.Config) { c.Hosts = []string{"studio.example.org"} }); err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"studio.example.org:8765", "Studio.Example.ORG:8765"} {
		q.host = host
		if status, res := send(s, q); status != 200 || !res.OK {
			t.Errorf("%s: %d %+v", host, status, res.Error)
		}
	}
	before := runs()
	for _, host := range []string{"studio.example.org:80", "other.example.org:8765", "studio.example.org"} {
		q.host = host
		if status, _ := send(s, q); status != 403 {
			t.Errorf("%s accepted: %d", host, status)
		}
	}
	if n := runs(); n != before {
		t.Errorf("refused requests ran %d scripts", n-before)
	}
}
