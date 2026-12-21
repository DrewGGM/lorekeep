package world

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"

	"pgregory.net/rapid"
)

// minAppliedShare is the share of generated actions that must be applied,
// so a generator that only produced rejections cannot pass for a test.
const minAppliedShare = 0.3

// minActionsForEveryType is how many generated actions it takes before
// every catalog action must have been applied at least once.
const minActionsForEveryType = 1000

// TestInvariantsHoldProperty applies sequences of 1 to 50 steps to small
// worlds, a step being an action or, one time in ten, a new turn, and
// checks after every action: the invariants of CheckInvariants, a clock
// that never goes back, a rejection that changes nothing, the same result
// for the same input, and an input left untouched (testing strategy §2,
// FF-8).
func TestInvariantsHoldProperty(t *testing.T) {
	applied := map[ActionType]int{}
	total := 0
	rapid.Check(t, func(t *rapid.T) {
		s := genState(t)
		if err := CheckInvariants(s); err != nil {
			t.Fatalf("generated state: %v", err)
		}
		for i := range rapid.IntRange(1, 50).Draw(t, "steps") {
			if rapid.IntRange(0, 9).Draw(t, "new turn") == 0 {
				s = genTurn(t, s, i+1)
				continue
			}
			a := genAction(t, s)
			next, ok := checkStep(t, s, a)
			total++
			if ok {
				applied[a.Type]++
				s = next
			}
		}
	})
	if t.Failed() {
		return
	}
	count := 0
	for _, spec := range catalog {
		count += applied[spec.typ]
		// A small replay (-rapid.checks under 100) may miss a rare type
		// by chance; the default run and CI's 10,000 do not.
		if applied[spec.typ] == 0 && total >= minActionsForEveryType {
			t.Errorf("no %s was ever applied", spec.typ)
		}
	}
	share := float64(count) / float64(total)
	t.Logf("applied %d of %d generated actions (%.0f %%): %v", count, total, 100*share, applied)
	if share < minAppliedShare {
		t.Errorf("only %.0f %% of the generated actions were applied, want at least %.0f %%", 100*share, 100*minAppliedShare)
	}
}

// checkStep applies a to s, fails t on any broken property, and returns
// the next state and whether a was applied.
func checkStep(t *rapid.T, s State, a Action) (State, bool) {
	before := snapshot(s)
	next, events, rej := applyTwice(t, s, before, a)
	if err := CheckInvariants(next); err != nil {
		t.Fatalf("%+v: %v", a, err)
	}
	if next.Minute < s.Minute {
		t.Fatalf("%+v: clock went from %d back to %d", a, s.Minute, next.Minute)
	}
	if rej != nil && (events != nil || !reflect.DeepEqual(next, before)) {
		t.Fatalf("%+v: rejected with %+v but changed the state or emitted %v", a, *rej, events)
	}
	return next, rej == nil
}

// applyTwice applies a to s twice, fails t if the two results differ or
// either call wrote to s, as before recorded it, or to its definition, and
// returns the result.
func applyTwice(t *rapid.T, s, before State, a Action) (State, []Event, *Rejection) {
	world := fmt.Sprintf("%#v", *s.World)
	next, events, rej := Apply(s, a)
	again, eventsAgain, rejAgain := Apply(s, a)
	if !reflect.DeepEqual(s, before) || fmt.Sprintf("%#v", *s.World) != world {
		t.Fatalf("%+v: Apply wrote to its input", a)
	}
	if !reflect.DeepEqual(next, again) || !reflect.DeepEqual(events, eventsAgain) || !reflect.DeepEqual(rej, rejAgain) {
		t.Fatalf("%+v: two calls on the same input gave different results", a)
	}
	return next, events, rej
}

// snapshot copies the state's own maps and plan slices deeply, so a write
// to any of them shows: clone of apply_test, plus the turn's maps and each
// plan. The definition is compared by its printed form instead.
func snapshot(s State) State {
	c := clone(s)
	c.Turn.Participants = maps.Clone(s.Turn.Participants)
	c.Turn.TrustAdjusted = maps.Clone(s.Turn.TrustAdjusted)
	for id, blocks := range s.Plans {
		c.Plans[id] = slices.Clone(blocks)
	}
	return c
}
