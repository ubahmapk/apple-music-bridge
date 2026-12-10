package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// publicKeys are the keys whose signature an update must carry, as hex,
// separated by commas. More than one lets a key be replaced: a release signed
// with the old key carries the new key in this list.
//
// It is empty until the project's release key has been made. With no key the
// program refuses to install anything, so nothing can be installed by mistake.
// A variable only so the update tests of the whole program can build with a
// throwaway key; releases use the value in this file.
var publicKeys = ""

// ErrNoKeys is returned when this build has no update key.
var ErrNoKeys = errors.New("this build has no update key, so it cannot install updates")

// TrustedKeys parses the keys built into the program.
func TrustedKeys() ([]ed25519.PublicKey, error) { return parseKeys(publicKeys) }

func parseKeys(list string) ([]ed25519.PublicKey, error) {
	var keys []ed25519.PublicKey
	for _, h := range strings.Split(list, ",") {
		h = strings.TrimSpace(h)
		if h == "" {
			continue
		}
		b, err := hex.DecodeString(h)
		if err != nil || len(b) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("a built-in update key is not valid: %q", h)
		}
		keys = append(keys, ed25519.PublicKey(b))
	}
	return keys, nil
}

// message is what a release signature covers. It names the version as well as
// the file, so an old signed release cannot be passed off as a newer one.
func message(version string, digest [sha256.Size]byte) []byte {
	return []byte("apple-music-bridge release\n" + version + "\n" + hex.EncodeToString(digest[:]) + "\n")
}

// Sign signs a release. The owner's signing script calls it; the program itself never
// holds a private key.
func Sign(key ed25519.PrivateKey, version string, digest [sha256.Size]byte) []byte {
	return ed25519.Sign(key, message(version, digest))
}

// Verify checks that sig is a signature of this version and file by one of keys.
func Verify(keys []ed25519.PublicKey, version string, digest [sha256.Size]byte, sig []byte) error {
	if len(keys) == 0 {
		return ErrNoKeys
	}
	msg := message(version, digest)
	for _, k := range keys {
		if ed25519.Verify(k, msg, sig) {
			return nil
		}
	}
	return errors.New("the update's signature is not from this project, so it was not installed")
}
