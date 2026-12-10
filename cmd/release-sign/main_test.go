package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ubahmapk/apple-music-bridge/internal/update"
)

func keygen(t *testing.T) (secret, public string) {
	t.Helper()
	var out bytes.Buffer
	if err := run([]string{"keygen"}, "", &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("keygen printed %q", out.String())
	}
	secret = strings.TrimPrefix(lines[0], "UPDATE_SIGNING_KEY=")
	public = strings.TrimPrefix(lines[1], "public key (hex)=")
	return secret, public
}

func TestSignedFileVerifiesWithThePublicKeyOnly(t *testing.T) {
	secret, public := keygen(t)

	var out bytes.Buffer
	if err := run([]string{"public"}, secret, &out); err != nil || strings.TrimSpace(out.String()) != public {
		t.Fatalf("public = %q, %v; want %q", out.String(), err, public)
	}

	zip := filepath.Join(t.TempDir(), "app.zip")
	content := []byte("the release")
	if err := os.WriteFile(zip, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"sign", zip, "0.3.0"}, secret, &out); err != nil {
		t.Fatal(err)
	}
	sig, err := os.ReadFile(zip + ".sig")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := hex.DecodeString(public)
	keys := []ed25519.PublicKey{b}
	if err := update.Verify(keys, "0.3.0", sha256.Sum256(content), sig); err != nil {
		t.Errorf("the program's own check rejected the signature: %v", err)
	}
	if err := update.Verify(keys, "0.4.0", sha256.Sum256(content), sig); err == nil {
		t.Error("the signature is good for another version")
	}
}

// No key is built into the program yet, so no signing key can match it.
func TestCheckKeyRefusesAKeyTheProgramDoesNotTrust(t *testing.T) {
	secret, _ := keygen(t)
	if err := run([]string{"check-key"}, secret, &bytes.Buffer{}); err == nil {
		t.Error("an untrusted key passed")
	}
	if err := run([]string{"check-key"}, "", &bytes.Buffer{}); err == nil {
		t.Error("a missing key passed")
	}
}

func TestRefusals(t *testing.T) {
	secret, _ := keygen(t)
	zip := filepath.Join(t.TempDir(), "app.zip")
	if err := os.WriteFile(zip, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		args   []string
		secret string
	}{
		{"no command", nil, secret},
		{"an unknown command", []string{"frobnicate"}, secret},
		{"no key", []string{"sign", zip, "0.3.0"}, ""},
		{"a key that is not one", []string{"sign", zip, "0.3.0"}, "not base64!"},
		{"a short key", []string{"sign", zip, "0.3.0"}, "AAAA"},
		{"a version with a suffix", []string{"sign", zip, "0.3.0-rc.1"}, secret},
		{"a version with a v", []string{"sign", zip, "v0.3.0"}, secret},
		{"a missing file", []string{"sign", zip + ".nope", "0.3.0"}, secret},
		{"too few arguments", []string{"sign", zip}, secret},
		{"public with no key", []string{"public"}, ""},
	}
	for _, c := range cases {
		if err := run(c.args, c.secret, &bytes.Buffer{}); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
}
