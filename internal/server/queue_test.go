package server

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ubahmapk/apple-music-bridge/internal/config"
	"github.com/ubahmapk/apple-music-bridge/internal/music"
)

// lab is a server whose fake osascript remembers a volume, so volume commands
// confirm, and logs the start of every command. A volume command sleeps for the
// number of seconds in the file sleep.<level>, so a test can make one slow.
type lab struct {
	*Server
	store *config.Store
	dir   string
	st    *stream
}

func newLab(t *testing.T) *lab {
	t.Helper()
	dir := t.TempDir()
	for name, v := range map[string]string{"vol": "5", "st": "paused", "log": ""} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	body := `#!/bin/sh
cat >/dev/null
d='` + dir + `'
case "$4" in
status) printf '{"ok":true,"data":{"state":"%s","volume":%s}}\n' "$(cat $d/st)" "$(cat $d/vol)" ;;
volume)
  echo "volume $5" >>$d/log
  sleep "$(cat $d/sleep.$5 2>/dev/null || echo 0)"
  echo "$5" >$d/vol
  echo '{"ok":true,"data":{}}' ;;
fade_out)
  echo "fade_out $5" >>$d/log
  echo 20 >$d/vol
  sleep "$(cat $d/fadesleep 2>/dev/null || echo 0)"
  echo 0 >$d/vol; echo stopped >$d/st
  echo '{"ok":true,"data":{}}' ;;
ramp)
  echo "ramp $5 $6" >>$d/log
  echo 20 >$d/vol
  sleep "$(cat $d/rampsleep 2>/dev/null || echo 0)"
  echo "$6" >$d/vol
  echo '{"ok":true,"data":{}}' ;;
pause) echo pause >>$d/log; echo paused >$d/st; echo '{"ok":true,"data":{}}' ;;
*) echo "$4" >>$d/log; echo '{"ok":true,"data":{}}' ;;
esac
`
	bin := filepath.Join(dir, "osascript")
	if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := config.Open(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(Options{Music: music.New(bin), Store: store, Listen: "127.0.0.1:8765", Version: "test", Heartbeat: time.Hour})
	t.Cleanup(s.Close)
	st, _ := s.subscribe(netip.MustParseAddr("127.0.0.1"))
	return &lab{Server: s, store: store, dir: dir, st: st}
}

// slow makes `volume level` take seconds.
func (l *lab) slow(t *testing.T, level string, seconds string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(l.dir, "sleep."+level), []byte(seconds), 0o600); err != nil {
		t.Fatal(err)
	}
}

// log is the commands started so far, in order.
func (l *lab) log() []string {
	b, _ := os.ReadFile(filepath.Join(l.dir, "log"))
	return strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(b)), "\n", ","))
}

func (l *lab) waitLog(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(l.log()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("log has %v, want %d entries", l.log(), n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// ask sends a command and returns the answer.
func (l *lab) ask(body string) result {
	q := good()
	q.body = body
	_, res := send(l.Server, q)
	return res
}

// askAsync sends a command that is expected to take a while.
func (l *lab) askAsync(body string) <-chan result {
	out := make(chan result, 1)
	go func() { out <- l.ask(body) }()
	return out
}

// results collects command_result events until it has n, keyed by id.
func (l *lab) results(t *testing.T, n int) map[string]result {
	t.Helper()
	got := map[string]result{}
	timeout := time.After(10 * time.Second)
	for len(got) < n {
		select {
		case e := <-l.st.events:
			if e.name != "command_result" {
				continue
			}
			var r result
			b, _ := json.Marshal(e.data)
			if err := json.Unmarshal(b, &r); err != nil {
				t.Fatal(err)
			}
			got[r.ID] = r
		case <-timeout:
			t.Fatalf("got %d results %+v, want %d", len(got), got, n)
		}
	}
	return got
}

func volume(level int, extra string) string {
	return fmt.Sprintf(`{"id":"v%d","name":"volume","args":{"level":%d}%s}`, level, level, extra)
}

func TestIdleCommandAnswersAtOnce(t *testing.T) {
	l := newLab(t)
	res := l.ask(volume(20, ""))
	if !res.OK || res.State == nil || res.State.Volume != 20 {
		t.Fatalf("%+v %+v", res.Error, res.State)
	}
}

func TestBusyCommandsQueueAndRunInOrder(t *testing.T) {
	l := newLab(t)
	l.slow(t, "60", "0.5")
	first := l.askAsync(volume(60, ""))
	l.waitLog(t, 1)

	a := l.ask(volume(61, ""))
	b := l.ask(`{"name":"volume","args":{"level":62}}`)
	if a.OK || a.Code != "queued" || a.ID != "v61" || a.Position != 1 || a.Waiting != 1 {
		t.Fatalf("first queued: %+v %+v", a.Error, a)
	}
	if b.Code != "queued" || b.ID == "" || b.Position != 2 || b.Waiting != 2 {
		t.Fatalf("second queued: %+v %+v", b.Error, b)
	}
	if r := <-first; !r.OK {
		t.Fatalf("running command: %+v", r.Error)
	}
	got := l.results(t, 2)
	if !got["v61"].OK || !got[b.ID].OK {
		t.Fatalf("results %+v", got)
	}
	if want := "volume,60,volume,61,volume,62"; strings.Join(l.log(), ",") != want {
		t.Fatalf("order %v", l.log())
	}
	if l.waiting() != 0 {
		t.Errorf("%d still waiting", l.waiting())
	}
}

func TestPauseJumpsAheadEmptiesQueueAndCancelsRunning(t *testing.T) {
	l := newLab(t)
	l.slow(t, "60", "5")
	first := l.askAsync(volume(60, ""))
	l.waitLog(t, 1)
	l.ask(volume(61, ""))

	start := time.Now()
	if res := l.ask(`{"id":"p","name":"pause"}`); res.Code != "queued" {
		t.Fatalf("pause: %+v", res.Error)
	}
	if r := <-first; r.OK || r.Code != "canceled" {
		t.Fatalf("running command: %+v", r.Error)
	}
	got := l.results(t, 2)
	if !got["p"].OK || got["v61"].Code != "canceled" {
		t.Fatalf("results %+v / %+v", got["p"], got["v61"])
	}
	if time.Since(start) > 3*time.Second {
		t.Errorf("pause waited %v for the running command", time.Since(start))
	}
	if want := "volume,60,pause"; strings.Join(l.log(), ",") != want {
		t.Fatalf("order %v", l.log())
	}
}

func TestUrgentFlagGoesAheadWithoutEmptyingTheQueue(t *testing.T) {
	l := newLab(t)
	l.slow(t, "60", "5")
	first := l.askAsync(volume(60, ""))
	l.waitLog(t, 1)
	l.ask(volume(61, ""))
	l.ask(volume(62, ""))

	if res := l.ask(`{"id":"m","name":"mute","urgent":true}`); res.Code != "queued" || res.Position != 1 {
		t.Fatalf("urgent mute: %+v %+v", res.Error, res)
	}
	if r := <-first; r.Code != "canceled" {
		t.Fatalf("running command: %+v", r.Error)
	}
	got := l.results(t, 3)
	for _, id := range []string{"m", "v61", "v62"} {
		if !got[id].OK {
			t.Errorf("%s: %+v", id, got[id].Error)
		}
	}
	if want := "volume,60,volume,0,volume,61,volume,62"; strings.Join(l.log(), ",") != want {
		t.Fatalf("order %v", l.log())
	}
}

func TestUrgentDoesNotCancelAnUrgentCommand(t *testing.T) {
	l := newLab(t)
	l.slow(t, "60", "0.5")
	first := l.askAsync(volume(60, `,"urgent":true`))
	l.waitLog(t, 1)
	l.ask(`{"id":"m","name":"mute","urgent":true}`)
	if r := <-first; !r.OK {
		t.Fatalf("urgent command was cut short: %+v", r.Error)
	}
	if got := l.results(t, 1); !got["m"].OK {
		t.Fatalf("%+v", got["m"].Error)
	}
}

func TestQueueFullAndRepeats(t *testing.T) {
	l := newLab(t)
	l.slow(t, "60", "0.5")
	first := l.askAsync(volume(60, ""))
	l.waitLog(t, 1)

	for i := 1; i <= maxWaiting; i++ {
		if res := l.ask(volume(60+i, "")); res.Code != "queued" {
			t.Fatalf("command %d: %+v", i, res.Error)
		}
	}
	if res := l.ask(volume(70, "")); res.Code != "queue_full" {
		t.Errorf("sixth command: %+v", res.Error)
	}
	<-first
	l.results(t, maxWaiting)
}

func TestRepeatOfTheLastWaitingCommandIsRefused(t *testing.T) {
	l := newLab(t)
	l.slow(t, "60", "0.5")
	first := l.askAsync(volume(60, ""))
	l.waitLog(t, 1)
	l.ask(volume(61, ""))
	if res := l.ask(`{"id":"again","name":"volume","args":{"level":61}}`); res.OK || res.Code != "duplicate" {
		t.Fatalf("%+v", res.Error)
	}
	<-first
	l.results(t, 1)
}

func TestWhichRepeatsAreMistakes(t *testing.T) {
	cmd := func(name string, args map[string]any) music.Command { return music.Command{Name: name, Args: args} }
	for _, tc := range []struct {
		a, b music.Command
		want bool
	}{
		{cmd("volume", map[string]any{"level": 5.0}), cmd("volume", map[string]any{"level": 5.0}), true},
		{cmd("volume", map[string]any{"level": 5.0}), cmd("volume", map[string]any{"level": 6.0}), false},
		{cmd("play", nil), cmd("play", map[string]any{}), false}, // nil and empty are told apart; harmless
		{cmd("pause", nil), cmd("pause", nil), true},
		{cmd("next", nil), cmd("next", nil), false},
		{cmd("previous", nil), cmd("previous", nil), false},
		{cmd("toggle", nil), cmd("toggle", nil), false},
		{cmd("seek", map[string]any{"seconds": 5.0}), cmd("seek", map[string]any{"seconds": 5.0}), false},
		{cmd("pause", nil), cmd("play", nil), false},
	} {
		if got := sameRepeat(tc.a, tc.b); got != tc.want {
			t.Errorf("%v then %v: got %v want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestQueueClearDropsWaitingAndLetsTheRunningOneFinish(t *testing.T) {
	l := newLab(t)
	l.slow(t, "60", "0.5")
	first := l.askAsync(volume(60, ""))
	l.waitLog(t, 1)
	l.ask(volume(61, ""))
	l.ask(volume(62, ""))

	if res := l.ask(`{"name":"queue_clear"}`); !res.OK {
		t.Fatalf("queue_clear: %+v", res.Error)
	}
	if r := <-first; !r.OK {
		t.Fatalf("running command: %+v", r.Error)
	}
	got := l.results(t, 2)
	if got["v61"].Code != "canceled" || got["v62"].Code != "canceled" {
		t.Fatalf("%+v", got)
	}
	if strings.Contains(strings.Join(l.log(), ","), "61") {
		t.Errorf("a dropped command ran: %v", l.log())
	}
}

func TestWaitingTooLongExpires(t *testing.T) {
	old := waitExpiry
	waitExpiry = 100 * time.Millisecond
	t.Cleanup(func() { waitExpiry = old })

	l := newLab(t)
	l.slow(t, "60", "0.6")
	first := l.askAsync(volume(60, ""))
	l.waitLog(t, 1)
	l.ask(volume(61, ""))
	<-first
	if got := l.results(t, 1); got["v61"].Code != "expired" {
		t.Fatalf("%+v", got["v61"])
	}
	if strings.Contains(strings.Join(l.log(), ","), "61") {
		t.Errorf("an expired command ran: %v", l.log())
	}
}

func TestControlSwitchedOffDropsWaitingCommands(t *testing.T) {
	l := newLab(t)
	l.slow(t, "60", "0.5")
	first := l.askAsync(volume(60, ""))
	l.waitLog(t, 1)
	l.ask(volume(61, ""))

	if err := l.store.Update(func(c *config.Config) { c.AllowControl = false }); err != nil {
		t.Fatal(err)
	}
	if got := l.results(t, 1); got["v61"].Code != "control_disabled" {
		t.Fatalf("%+v", got["v61"])
	}
	<-first
	time.Sleep(100 * time.Millisecond)
	if strings.Contains(strings.Join(l.log(), ","), "61") {
		t.Errorf("a command ran after control was switched off: %v", l.log())
	}
}

func TestUpdateIsRefusedWhileTheQueueHasWork(t *testing.T) {
	l := newLab(t)
	allowUpdates(t, l.store)
	starts := 0
	l.SetUpdater(func() (string, error) { starts++; return "0.3.0", nil })
	l.slow(t, "60", "0.5")
	first := l.askAsync(volume(60, ""))
	l.waitLog(t, 1)
	l.ask(volume(61, ""))
	if res := l.ask(`{"name":"update"}`); res.Code != "busy" || starts != 0 {
		t.Fatalf("%+v, %d starts", res.Error, starts)
	}
	<-first
	l.results(t, 1)
	deadline := time.Now().Add(5 * time.Second)
	for l.queueBusy() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if res := l.ask(`{"name":"update"}`); !res.OK || starts != 1 {
		t.Fatalf("afterwards: %+v, %d starts", res.Error, starts)
	}
}

func TestUpdateHoldDropsWaitingCommands(t *testing.T) {
	l := newLab(t)
	l.slow(t, "60", "0.5")
	first := l.askAsync(volume(60, ""))
	l.waitLog(t, 1)
	l.ask(volume(61, ""))

	release := l.HoldCommands() // waits for the running command, then holds
	defer release()
	if r := <-first; !r.OK {
		t.Fatalf("running command: %+v", r.Error)
	}
	if got := l.results(t, 1); got["v61"].Code != "busy" {
		t.Fatalf("%+v", got["v61"])
	}
}

func TestBadCommandIsRefusedBeforeItQueues(t *testing.T) {
	l := newLab(t)
	l.slow(t, "60", "0.5")
	first := l.askAsync(volume(60, ""))
	l.waitLog(t, 1)
	if res := l.ask(`{"name":"volume","args":{"level":500}}`); res.Code != "bad_args" {
		t.Fatalf("%+v", res.Error)
	}
	if res := l.ask(`{"name":"nonsense"}`); res.Code != "bad_command" {
		t.Fatalf("%+v", res.Error)
	}
	<-first
}

func TestCloseCancelsTheRunningCommand(t *testing.T) {
	l := newLab(t)
	l.slow(t, "60", "5")
	first := l.askAsync(volume(60, ""))
	l.waitLog(t, 1)
	l.ask(volume(61, ""))
	l.Close()
	if r := <-first; r.Code != "canceled" {
		t.Fatalf("running command: %+v", r.Error)
	}
	if res := l.ask(volume(62, "")); res.Code != "busy" {
		t.Fatalf("after close: %+v", res.Error)
	}
}

func TestQueueCountIsAnnounced(t *testing.T) {
	l := newLab(t)
	l.slow(t, "60", "0.4")
	first := l.askAsync(volume(60, ""))
	l.waitLog(t, 1)
	l.ask(volume(61, ""))
	var seen []int
	deadline := time.After(10 * time.Second)
	for len(seen) < 2 {
		select {
		case e := <-l.st.events:
			if q, ok := e.data.(queueEvent); ok && e.name == "queue" {
				seen = append(seen, q.Waiting)
			}
		case <-deadline:
			t.Fatalf("saw %v", seen)
		}
	}
	<-first
	if seen[0] != 1 || seen[1] != 0 {
		t.Fatalf("saw %v", seen)
	}
}

func TestConcurrentSubmittersAllGetAnAnswer(t *testing.T) {
	l := newLab(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	counts := map[string]int{}
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := l.ask(volume(10+i, ""))
			code := "ok"
			if res.Error != nil {
				code = res.Code
			}
			mu.Lock()
			counts[code]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if queued := counts["queued"]; queued > 0 {
		l.results(t, queued) // every queued command reports back
	}
	for code := range counts {
		switch code {
		case "ok", "queued", "queue_full", "duplicate":
		default:
			t.Errorf("unexpected answer %q (%v)", code, counts)
		}
	}
}

func TestIdleCommandNeverShowsAsWaiting(t *testing.T) {
	l := newLab(t)
	if res := l.ask(volume(20, "")); !res.OK {
		t.Fatalf("%+v", res.Error)
	}
	time.Sleep(100 * time.Millisecond)
	for len(l.st.events) > 0 {
		if e := <-l.st.events; e.name == "queue" {
			t.Errorf("an idle command sent a queue event: %+v", e.data)
		}
	}
}
