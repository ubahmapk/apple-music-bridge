package main

import (
	"regexp"
	"testing"
)

// The version is a semantic version: major.minor.patch, with build metadata allowed.
func TestVersionIsSemver(t *testing.T) {
	semver := regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)
	if !semver.MatchString(version) {
		t.Errorf("version %q is not a semantic version", version)
	}
	if v := versionWith("0.2.0\n", "abc1234.dirty"); v != "0.2.0+abc1234.dirty" || !semver.MatchString(v) {
		t.Errorf("version with a build is %q", v)
	}
}
