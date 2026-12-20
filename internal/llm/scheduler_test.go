package llm_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"lorekeep/internal/llm"
)

// held is a model whose calls report that they started, then run until
// their context ends or the test lets them finish.
type held struct {
	started chan llm.Priority
	finish  chan struct{}
}

func newHeld() *held {
	return &held{started: make(chan llm.Priority, 8), finish: make(chan struct{})}
}

func (h *held) Chat(ctx context.Context, req llm.ChatRequest, _ func(string)) (llm.ChatResult, error) {
	h.started <- req.Priority
	select {
	case <-ctx.Done():
		return llm.ChatResult{}, ctx.Err()
	case <-h.finish:
		return llm.ChatResult{Text: "done"}, nil
	}
}

// call runs one Chat of priority p in the background and returns its error.
func call(ctx context.Context, s *llm.Scheduler, p llm.Priority) <-chan error {
	errc := make(chan error, 1)
	go func() {
		_, err := s.Chat(ctx, llm.ChatRequest{Priority: p}, nil)
		errc <- err
	}()
	return errc
}

func waitStart(t *testing.T, h *held, want llm.Priority) {
	t.Helper()
	select {
	case p := <-h.started:
		if p != want {
			t.Fatalf("started priority %d, want %d", p, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("no call of priority %d started", want)
	}
}

func assertIdle(t *testing.T, h *held) {
	t.Helper()
	select {
	case p := <-h.started:
		t.Fatalf("a call of priority %d started, want none yet", p)
	case <-time.After(50 * time.Millisecond):
	}
}

// FF-7: with one slot, an interactive call cancels the background call
// that holds it and starts within 200 ms.
func TestSchedulerPreemptsBackground(t *testing.T) {
	h := newHeld()
	s := llm.NewScheduler(h, 1)
	bg := call(context.Background(), s, llm.Background)
	waitStart(t, h, llm.Background)

	asked := time.Now()
	turn := call(context.Background(), s, llm.Interactive)
	waitStart(t, h, llm.Interactive)
	if waited := time.Since(asked); waited > 200*time.Millisecond {
		t.Errorf("interactive call started after %v, want at most 200 ms", waited)
	}
	if err := <-bg; !errors.Is(err, llm.ErrPreempted) {
		t.Errorf("background call = %v, want ErrPreempted", err)
	}
	close(h.finish)
	if err := <-turn; err != nil {
		t.Errorf("interactive call = %v, want nil", err)
	}
}

// Background calls run one at a time and wait while an interactive call is
// running or waiting.
func TestSchedulerRunsBackgroundOneAtATime(t *testing.T) {
	h := newHeld()
	s := llm.NewScheduler(h, 2)
	turn := call(context.Background(), s, llm.Interactive)
	waitStart(t, h, llm.Interactive)
	first := call(context.Background(), s, llm.Background)
	waitStart(t, h, llm.Background)
	second := call(context.Background(), s, llm.Background)
	assertIdle(t, h)

	close(h.finish)
	for _, errc := range []<-chan error{turn, first} {
		if err := <-errc; err != nil {
			t.Errorf("call = %v, want nil", err)
		}
	}
	waitStart(t, h, llm.Background)
	if err := <-second; err != nil {
		t.Errorf("second background call = %v, want nil", err)
	}
}

// With one slot taken by an interactive call, a background call waits for
// it rather than run beside it.
func TestSchedulerBackgroundWaitsForTheTurn(t *testing.T) {
	h := newHeld()
	s := llm.NewScheduler(h, 1)
	turn := call(context.Background(), s, llm.Interactive)
	waitStart(t, h, llm.Interactive)
	bg := call(context.Background(), s, llm.Background)
	assertIdle(t, h)
	h.finish <- struct{}{}
	if err := <-turn; err != nil {
		t.Fatalf("interactive call = %v", err)
	}
	waitStart(t, h, llm.Background)
	close(h.finish)
	if err := <-bg; err != nil {
		t.Errorf("background call = %v, want nil", err)
	}
}

// With two slots, as a hosted model has, an interactive and a background
// call run side by side: the turn does not cancel the background work.
func TestSchedulerConcurrencyTwoRunsBoth(t *testing.T) {
	h := newHeld()
	s := llm.NewScheduler(h, 2)
	bg := call(context.Background(), s, llm.Background)
	waitStart(t, h, llm.Background)
	turn := call(context.Background(), s, llm.Interactive)
	waitStart(t, h, llm.Interactive)
	close(h.finish)
	for _, errc := range []<-chan error{bg, turn} {
		if err := <-errc; err != nil {
			t.Errorf("call = %v, want nil", err)
		}
	}
}

// A caller that gives up while waiting leaves without a slot and lets the
// others go on.
func TestSchedulerWaiterCanGiveUp(t *testing.T) {
	h := newHeld()
	s := llm.NewScheduler(h, 1)
	turn := call(context.Background(), s, llm.Interactive)
	waitStart(t, h, llm.Interactive)
	ctx, cancel := context.WithCancel(context.Background())
	second := call(ctx, s, llm.Interactive)
	assertIdle(t, h)
	cancel()
	if err := <-second; !errors.Is(err, context.Canceled) {
		t.Errorf("abandoned call = %v, want context.Canceled", err)
	}
	h.finish <- struct{}{}
	if err := <-turn; err != nil {
		t.Errorf("first call = %v, want nil", err)
	}
	// The background call is not held back by the caller who left.
	bg := call(context.Background(), s, llm.Background)
	waitStart(t, h, llm.Background)
	close(h.finish)
	if err := <-bg; err != nil {
		t.Errorf("background call = %v, want nil", err)
	}
}
