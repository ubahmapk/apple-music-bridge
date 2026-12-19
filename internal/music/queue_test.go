package music

import (
	"context"
	"testing"
	"time"
)

func TestPreemptedCommandAnswersCanceled(t *testing.T) {
	m := fake(t, `case "$4" in status) echo '{"ok":true,"data":{"state":"paused","volume":5}}' ;; *) sleep 30 ;; esac`)
	ctx, cancel := context.WithCancelCause(context.Background())
	go func() {
		time.Sleep(300 * time.Millisecond)
		cancel(ErrPreempted)
	}()
	start := time.Now()
	_, err := m.Do(ctx, Command{Name: "volume", Args: map[string]any{"level": 50.0}})
	if got := code(err); got != "canceled" || time.Since(start) > 5*time.Second {
		t.Fatalf("got %q after %v", got, time.Since(start))
	}
}

func TestHoldMakesPollingStandDown(t *testing.T) {
	m := fake(t, paused)
	release := m.Hold()
	if _, ran, err := m.Poll(context.Background()); ran || err != nil {
		t.Fatalf("poll ran while held: %v %v", ran, err)
	}
	release()
	if _, ran, err := m.Poll(context.Background()); !ran || err != nil {
		t.Fatalf("poll after release: %v %v", ran, err)
	}
}

func TestValidateRefusesWithoutRunning(t *testing.T) {
	if err := Validate(Command{Name: "volume", Args: map[string]any{"level": 500.0}}); code(err) != "bad_args" {
		t.Errorf("bad level: %v", err)
	}
	if err := Validate(Command{Name: "nonsense"}); code(err) != "bad_command" {
		t.Errorf("unknown: %v", err)
	}
	if err := Validate(Command{Name: "pause"}); err != nil {
		t.Errorf("pause: %v", err)
	}
}
