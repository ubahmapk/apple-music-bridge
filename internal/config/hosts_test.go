package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestParseHosts(t *testing.T) {
	got, err := ParseHosts([]string{" Studio.Example.org. ", "studio.example.org", "foh-mac"})
	if err != nil || !slices.Equal(got, []string{"studio.example.org", "foh-mac"}) {
		t.Fatalf("got %v %v", got, err)
	}
	if got, err := ParseHosts(nil); err != nil || got == nil || len(got) != 0 {
		t.Errorf("empty: %v %v", got, err)
	}
	for _, bad := range []string{"", "192.0.2.1", "::1", "host:8765", "*.example.org", "a b", "-x.org", "x..org", "http://x.org", "x/y"} {
		if _, err := ParseHosts([]string{bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestLoadChecksHosts(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		p := filepath.Join(dir, "c.toml")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	c, err := Load(write("hosts = [\"Studio.Example.org\"]\n"))
	if err != nil || !slices.Equal(c.Hosts, []string{"studio.example.org"}) {
		t.Fatalf("good file: %+v %v", c, err)
	}
	if _, err := Load(write("hosts = [\"10.0.0.5\"]\n")); err == nil {
		t.Error("an IP address in hosts was accepted")
	}
	if c, err := Load(write("listen = \"127.0.0.1:8765\"\n")); err != nil || len(c.Hosts) != 0 {
		t.Errorf("no hosts key: %+v %v", c, err)
	}
}
