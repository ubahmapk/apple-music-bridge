// Command release-sign makes and uses the key that signs releases of the
// bridge. The owner runs it on their own Mac (scripts/sign-release.sh); the bridge itself only holds the public
// half.
//
//	release-sign keygen                 print a new key pair
//	release-sign public                 print the public key of UPDATE_SIGNING_KEY
//	release-sign check-key              fail unless that key is built into the bridge
//	release-sign sign <zip> <version>   write <zip>.sig
//
// The private key is passed only in the UPDATE_SIGNING_KEY environment
// variable (the base64 seed that keygen printed), never as an argument or file.
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"

	"github.com/ubahmapk/apple-music-bridge/internal/update"
)

var plain = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

func main() {
	if err := run(os.Args[1:], os.Getenv("UPDATE_SIGNING_KEY"), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "release-sign:", err)
		os.Exit(1)
	}
}

func run(args []string, secret string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: release-sign keygen | public | sign <zip> <version>")
	}
	switch args[0] {
	case "keygen":
		pub, priv, err := ed25519.GenerateKey(nil)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(out, "UPDATE_SIGNING_KEY=%s\npublic key (hex)=%s\n", base64.StdEncoding.EncodeToString(priv.Seed()), hex.EncodeToString(pub))
		return nil
	case "public":
		priv, err := privateKey(secret)
		if err != nil {
			return err
		}
		pub, ok := priv.Public().(ed25519.PublicKey)
		if !ok {
			return errors.New("the key has no public half")
		}
		_, _ = fmt.Fprintln(out, hex.EncodeToString(pub))
		return nil
	case "check-key":
		// A release signed with a key the bridge does not trust could never be
		// installed, so stop before publishing one.
		priv, err := privateKey(secret)
		if err != nil {
			return err
		}
		keys, err := update.TrustedKeys()
		if err != nil {
			return err
		}
		pub, ok := priv.Public().(ed25519.PublicKey)
		if !ok || !slices.ContainsFunc(keys, func(k ed25519.PublicKey) bool { return k.Equal(pub) }) {
			return errors.New("the signing key is not one of the keys built into this version of the bridge")
		}
		return nil
	case "sign":
		if len(args) != 3 {
			return errors.New("usage: release-sign sign <zip> <version>")
		}
		return sign(args[1], args[2], secret)
	}
	return fmt.Errorf("unknown command %q", args[0])
}

func privateKey(secret string) (ed25519.PrivateKey, error) {
	if secret == "" {
		return nil, errors.New("UPDATE_SIGNING_KEY is not set")
	}
	seed, err := base64.StdEncoding.DecodeString(secret)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("UPDATE_SIGNING_KEY is not a key made by keygen")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func sign(zipPath, version, secret string) error {
	if !plain.MatchString(version) {
		return fmt.Errorf("the version must look like 1.2.3, not %q", version)
	}
	priv, err := privateKey(secret)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(zipPath) //nolint:gosec // the signing script names the file it just downloaded
	if err != nil {
		return err
	}
	sig := update.Sign(priv, version, sha256.Sum256(data))
	return os.WriteFile(zipPath+".sig", sig, 0o644) //nolint:gosec // a signature is public
}
