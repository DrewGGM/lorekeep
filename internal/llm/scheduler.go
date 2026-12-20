package llm

import (
	"context"
	"errors"
	"sync"
)

// ErrPreempted is what a background request returns when the scheduler
// cancelled it to let an interactive one start (FF-7). The caller may queue
// it again.
var ErrPreempted = errors.New("llm: background request preempted by an interactive one")

// Scheduler is a Client that shares one model between the turns the player
// waits on and the background work of the characters (architecture section
// 6): at most concurrency calls run at once, background calls one at a
// time and only while no interactive call waits, and an interactive call
// that finds every slot taken cancels the background one to take its slot.
type Scheduler struct {
	c           Client
	concurrency int

	mu sync.Mutex
	// changed is closed and replaced whenever a call starts or ends, so
	// waiters look again.
	changed chan struct{}
	running int
	// background is the cancel of the background call running, if any.
	background         context.CancelCauseFunc
	interactiveWaiting int
}

// NewScheduler returns a Scheduler over c running at most concurrency calls
// at once: 1 for a local model, which has room for one, 2 for a hosted one.
func NewScheduler(c Client, concurrency int) *Scheduler {
	return &Scheduler{c: c, concurrency: concurrency, changed: make(chan struct{})}
}

// Chat implements Client, waiting for a slot of req.Priority first.
func (s *Scheduler) Chat(ctx context.Context, req ChatRequest, onDelta func(string)) (ChatResult, error) {
	callCtx, done, err := s.acquire(ctx, req.Priority)
	if err != nil {
		return ChatResult{}, err
	}
	defer done()
	res, err := s.c.Chat(callCtx, req, onDelta)
	if err != nil && errors.Is(context.Cause(callCtx), ErrPreempted) {
		return ChatResult{}, ErrPreempted
	}
	return res, err
}

// acquire waits until a call of priority p may start, then counts it as
// running. It returns the context the call runs with, which the scheduler
// cancels to preempt a background call, and the function that ends it.
func (s *Scheduler) acquire(ctx context.Context, p Priority) (context.Context, func(), error) {
	s.mu.Lock()
	if p == Interactive {
		s.interactiveWaiting++
	}
	for !s.mayStart(p) {
		if p == Interactive && s.running == s.concurrency && s.background != nil {
			s.background(ErrPreempted)
		}
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			s.mu.Lock()
			if p == Interactive {
				s.interactiveWaiting--
				s.notify()
			}
			s.mu.Unlock()
			return nil, nil, ctx.Err()
		}
		s.mu.Lock()
	}
	callCtx, cancel := context.WithCancelCause(ctx)
	s.running++
	if p == Interactive {
		s.interactiveWaiting--
	} else {
		s.background = cancel
	}
	s.notify()
	s.mu.Unlock()
	return callCtx, func() { s.release(p, cancel) }, nil
}

// mayStart reports whether a call of priority p may take a slot now.
func (s *Scheduler) mayStart(p Priority) bool {
	if s.running >= s.concurrency {
		return false
	}
	return p == Interactive || s.background == nil && s.interactiveWaiting == 0
}

func (s *Scheduler) release(p Priority, cancel context.CancelCauseFunc) {
	cancel(nil)
	s.mu.Lock()
	s.running--
	if p == Background {
		s.background = nil
	}
	s.notify()
	s.mu.Unlock()
}

// notify wakes every waiter; the caller holds mu.
func (s *Scheduler) notify() {
	close(s.changed)
	s.changed = make(chan struct{})
}
