// Package update finds, downloads, verifies and installs newer releases of the
// bridge. It only runs when the owner chooses it from the menu, or when
// Companion asks and the owner has allowed that, and sends no information about
// this Mac. An update is installed only if it carries a
// signature from one of the keys built into the program.
package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// API is the one address that is asked.
	API = "https://api.github.com/repos/ubahmapk/apple-music-bridge/releases/latest"
	// Page is where releases are listed.
	Page = "https://github.com/ubahmapk/apple-music-bridge/releases"
	// DownloadPrefix is where every release file must come from.
	DownloadPrefix = Page + "/download/"
)

// Result is what the check found.
type Result struct {
	Current string // this build
	Latest  string // the newest release tag; empty when there is none
	URL     string // that release's page
	None    bool   // no release has been published
	Newer   bool   // Latest is newer than Current
	Unknown bool   // Current is not a release build, so it cannot be compared

	// Version is Latest without the leading v, when Latest is a plain
	// MAJOR.MINOR.PATCH release.
	Version string
	// ZipURL and SigURL are the release's app and its signature, set only when
	// both exist under DownloadPrefix with exactly the expected names.
	ZipURL, SigURL string
}

var plainTag = regexp.MustCompile(`^v(\d+\.\d+\.\d+)$`)

// ZipName is the file name of the app in a release.
func ZipName(version string) string { return "Apple-Music-Bridge-" + version + "-arm64.zip" }

// Installable reports whether this release is newer and can be installed:
// it has the app and its signature.
func (r Result) Installable() bool { return r.Newer && r.ZipURL != "" && r.SigURL != "" }

var semver = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)`)

// parse reads the leading major.minor.patch of a tag or a `git describe` build
// such as v0.2.0-3-gabc123.
func parse(s string) ([3]int, bool) {
	m := semver.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return [3]int{}, false
	}
	var v [3]int
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, true
}

func less(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// Check asks api for the latest release. A 404 means there is none yet.
func Check(ctx context.Context, client *http.Client, api, current string) (Result, error) {
	r := Result{Current: current}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api, nil)
	if err != nil {
		return r, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "apple-music-bridge")
	resp, err := client.Do(req)
	if err != nil {
		return r, fmt.Errorf("could not reach GitHub: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		r.None = true
		return r, nil
	}
	if resp.StatusCode != http.StatusOK {
		return r, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var body struct {
		Tag    string `json:"tag_name"`
		URL    string `json:"html_url"`
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil || body.Tag == "" {
		return r, fmt.Errorf("GitHub's answer was not understood")
	}
	r.Latest, r.URL = body.Tag, body.URL
	if !strings.HasPrefix(r.URL, Page+"/") {
		r.URL = Page // never open an address the answer chose
	}
	if m := plainTag.FindStringSubmatch(r.Latest); m != nil {
		r.Version = m[1]
		zip := ZipName(r.Version)
		want := DownloadPrefix + r.Latest + "/"
		for _, a := range body.Assets {
			switch {
			case a.Name == zip && a.URL == want+zip:
				r.ZipURL = a.URL
			case a.Name == zip+".sig" && a.URL == want+zip+".sig":
				r.SigURL = a.URL
			}
		}
	}
	latest, ok := parse(r.Latest)
	cur, curOK := parse(current)
	switch {
	case !curOK:
		r.Unknown = true
	case ok:
		r.Newer = less(cur, latest)
	}
	return r, nil
}

// Message is what the owner is told.
func (r Result) Message() string {
	switch {
	case r.None:
		return fmt.Sprintf("No release has been published yet. This build is %s.", r.Current)
	case r.Unknown:
		return fmt.Sprintf("This build (%s) is not a release build, so it cannot be compared. The latest release is %s.", r.Current, r.Latest)
	case r.Newer:
		return fmt.Sprintf("A newer version is available: %s. This build is %s.", r.Latest, r.Current)
	}
	return fmt.Sprintf("This build (%s) is up to date. The latest release is %s.", r.Current, r.Latest)
}

// Offer reports whether the owner should be offered the release page.
func (r Result) Offer() bool { return r.Newer || r.Unknown }
