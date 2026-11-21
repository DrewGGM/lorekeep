package trace

import (
	"testing"
	"time"
)

// clock returns a now function that advances by the given steps, one per
// call, so every stage gets a known duration.
func clock(t *testing.T, steps ...time.Duration) func() time.Time {
	t.Helper()
	at := time.Unix(1_700_000_000, 0)
	return func() time.Time {
		if len(steps) == 0 {
			t.Fatal("clock read more often than the test planned")
		}
		at = at.Add(steps[0])
		steps = steps[1:]
		return at
	}
}

func TestSpanTimesEachStageFromThePreviousMark(t *testing.T) {
	ms := time.Millisecond
	// Start, guard, retrieve, decide, engine, TTFT, speak, finish.
	s := start("turn-1", clock(t, 0, 5*ms, 20*ms, 300*ms, 7*ms, 40*ms, 60*ms, 2*ms))
	s.Mark(Guard)
	s.Mark(Retrieve)
	s.Mark(Decide)
	s.Mark(Engine)
	s.Mark(TTFT)
	s.Mark(Speak)
	got := s.Finish(TurnTrace{Status: "done"})

	want := [stageCount]int64{Guard: 5, Embed: 0, Retrieve: 20, Decide: 300, Engine: 7, TTFT: 372, Speak: 100, Total: 434}
	if got.Ms != want {
		t.Errorf("stage ms = %v, want %v", got.Ms, want)
	}
	if got.TurnID != "turn-1" || got.Status != "done" || !got.Started.Equal(time.Unix(1_700_000_000, 0)) {
		t.Errorf("trace = %+v, want turn-1, done and the start time", got)
	}
}
