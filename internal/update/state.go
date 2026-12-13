package update

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// NewNonce makes the one-time word that ties a restart to its marker file.
func NewNonce() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// writeAtomic replaces path in one step, so a reader never sees half a file.
func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// The new bridge reports to the watchdog through a marker file with one line:
//
//	started <pid> <nonce>   it is running and about to listen
//	healthy <nonce>         it has been listening for a few seconds
//	failed <nonce>          it could not start
//
// A line with another nonce is from some other attempt and is ignored.

// MarkStarted says the new bridge is running. The Mark functions do nothing when
// marker is empty, which is every ordinary start.
func MarkStarted(marker, nonce string) error {
	return mark(marker, "started "+strconv.Itoa(os.Getpid())+" "+nonce)
}

// MarkHealthy says the new bridge is working.
func MarkHealthy(marker, nonce string) error { return mark(marker, "healthy "+nonce) }

// MarkFailed says the new bridge could not start.
func MarkFailed(marker, nonce string) error { return mark(marker, "failed "+nonce) }

func mark(marker, line string) error {
	if marker == "" {
		return nil
	}
	return writeAtomic(marker, []byte(line+"\n"))
}

// Marker is what the marker file says.
type Marker struct {
	PID     int // from "started"; 0 if none
	Healthy bool
	Failed  bool
}

// ReadMarker reads the marker, counting only lines with this nonce. A missing
// file is an empty answer.
func ReadMarker(marker, nonce string) Marker {
	var m Marker
	b, err := os.ReadFile(marker) //nolint:gosec // marker is a path the program chose
	if err != nil {
		return m
	}
	f := strings.Fields(string(b))
	switch {
	case len(f) == 3 && f[0] == "started" && f[2] == nonce:
		m.PID, _ = strconv.Atoi(f[1])
	case len(f) == 2 && f[0] == "healthy" && f[1] == nonce:
		m.Healthy = true
	case len(f) == 2 && f[0] == "failed" && f[1] == nonce:
		m.Failed = true
	}
	return m
}

// Outcome is what happened to the last update, kept for the menu to show.
type Outcome struct {
	At     time.Time `json:"at"`
	From   string    `json:"from"`
	To     string    `json:"to"`
	Result string    `json:"result"` // "updated" or "rolled_back"
	Reason string    `json:"reason,omitempty"`
}

// WriteOutcome saves the outcome.
func WriteOutcome(path string, o Outcome) error {
	b, err := json.Marshal(o)
	if err != nil {
		return err
	}
	return writeAtomic(path, b)
}

// ReadOutcome reads and clears the saved outcome. ok is false when there is none.
func ReadOutcome(path string) (o Outcome, ok bool) {
	b, err := os.ReadFile(path) //nolint:gosec // path is a file the program chose
	if err != nil {
		return o, false
	}
	_ = os.Remove(path)
	if json.Unmarshal(b, &o) != nil {
		return Outcome{}, false
	}
	return o, true
}

// Paths are the files an update uses, kept next to the settings file.
type Paths struct{ Marker, Outcome, Remote string }

// PathsFor returns them for the settings file at config.
func PathsFor(config string) Paths {
	dir := filepath.Dir(config)
	return Paths{Marker: filepath.Join(dir, "update-marker"), Outcome: filepath.Join(dir, "update-result.json"), Remote: filepath.Join(dir, "update-remote")}
}

// StageDir is where an update is prepared, next to the app so a swap stays on
// one disk.
func StageDir(app string) string {
	return filepath.Join(filepath.Dir(app), stageName)
}

const (
	pendingFile = "PENDING"
	stageName   = ".apple-music-bridge-update"
)

// InStage reports whether app is the old copy kept in a staging folder rather
// than the installed app.
func InStage(app string) bool {
	return slices.Contains(strings.Split(filepath.ToSlash(app), "/"), stageName)
}

// Clear removes the staging folder of an update that did not finish. Only the
// owner's choice from the menu calls it.
func Clear(app string) error {
	if _, ok := Leftover(app); !ok {
		return nil
	}
	return os.RemoveAll(StageDir(app))
}

// Leftover reports whether an update was started and never finished: the
// previous version is still on disk, kept in case it is needed.
func Leftover(app string) (previous string, ok bool) {
	dir := StageDir(app)
	if _, err := os.Stat(filepath.Join(dir, pendingFile)); err != nil {
		return "", false
	}
	return filepath.Join(dir, "new", AppName), true
}

var errPending = errors.New("an earlier update was never finished; the previous version is kept next to the app")

func pendingErr(dir string) error { return fmt.Errorf("%w, in %s", errPending, dir) }
