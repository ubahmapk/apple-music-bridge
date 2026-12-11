package main

import (
	"regexp"
	"testing"
)

// The version people see is the plain release number: major.minor.patch, with
// no commit or other build metadata, so the menu and the update check agree.
func TestVersionIsPlainSemver(t *testing.T) {
	plain := regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	if !plain.MatchString(version) {
		t.Errorf("version %q is not a plain major.minor.patch", version)
	}
}
