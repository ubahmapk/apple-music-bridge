package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
)

func TestParseKeys(t *testing.T) {
	pub, _ := keypair(t)
	good := hex.EncodeToString(pub)
	if keys, err := parseKeys(""); err != nil || len(keys) != 0 {
		t.Errorf("empty list: %v, %v", keys, err)
	}
	if keys, err := parseKeys(good + ", " + good); err != nil || len(keys) != 2 {
		t.Errorf("two keys: %v, %v", keys, err)
	}
	for _, bad := range []string{"zz", good[:10], good + "00"} {
		if _, err := parseKeys(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestVerify(t *testing.T) {
	pub, priv := keypair(t)
	other, otherPriv := keypair(t)
	digest := sha256.Sum256([]byte("the app"))
	sig := Sign(priv, "0.3.0", digest)

	if err := Verify([]ed25519.PublicKey{pub}, "0.3.0", digest, sig); err != nil {
		t.Errorf("a good signature failed: %v", err)
	}
	// Either of two keys is enough, so a key can be replaced.
	if err := Verify([]ed25519.PublicKey{other, pub}, "0.3.0", digest, sig); err != nil {
		t.Errorf("second key not tried: %v", err)
	}
	cases := []struct {
		name    string
		keys    []ed25519.PublicKey
		version string
		digest  [32]byte
		sig     []byte
	}{
		{"another key", []ed25519.PublicKey{other}, "0.3.0", digest, sig},
		{"signed by another key", []ed25519.PublicKey{pub}, "0.3.0", digest, Sign(otherPriv, "0.3.0", digest)},
		{"an old release passed off as a newer one", []ed25519.PublicKey{pub}, "0.4.0", digest, sig},
		{"a different file", []ed25519.PublicKey{pub}, "0.3.0", sha256.Sum256([]byte("another app")), sig},
		{"a cut-short signature", []ed25519.PublicKey{pub}, "0.3.0", digest, sig[:10]},
		{"no signature", []ed25519.PublicKey{pub}, "0.3.0", digest, nil},
	}
	for _, c := range cases {
		if err := Verify(c.keys, c.version, c.digest, c.sig); err == nil || errors.Is(err, ErrNoKeys) {
			t.Errorf("%s: accepted (err %v)", c.name, err)
		}
	}
	if err := Verify(nil, "0.3.0", digest, sig); !errors.Is(err, ErrNoKeys) {
		t.Errorf("no keys: %v", err)
	}
}

// A malformed key in the source must fail the tests, not be found by the first
// person who tries to update.
func TestBuiltInKeysAreWellFormed(t *testing.T) {
	if _, err := TrustedKeys(); err != nil {
		t.Errorf("the keys built into the program do not parse: %v", err)
	}
}

// The release key is built in, so this build can install updates. Removing the
// key by mistake would silently turn self-update off.
func TestThisBuildHasTheReleaseKey(t *testing.T) {
	keys, err := TrustedKeys()
	if err != nil || len(keys) == 0 {
		t.Fatalf("TrustedKeys = %d keys, %v", len(keys), err)
	}
	if _, err := NewInstaller(); err != nil {
		t.Errorf("NewInstaller: %v", err)
	}
}

func TestNoKeysMeansNoInstalls(t *testing.T) {
	old := publicKeys
	t.Cleanup(func() { publicKeys = old })
	publicKeys = ""
	if _, err := NewInstaller(); !errors.Is(err, ErrNoKeys) {
		t.Errorf("err = %v, want ErrNoKeys", err)
	}
}
