package world

import (
	"reflect"
	"slices"
	"strconv"
	"testing"
)

// The fixture is at minute 720 of day 1, which is block 2.

func TestCommitTo(t *testing.T) {
	tests := []struct {
		name  string
		block int
		want  PlanBlock
	}{
		{name: "next block", block: 3, want: PlanBlock{Day: 1, StartMinute: 1080, EndMinute: 1440, Place: "saltpans", Source: "commitment"}},
		{name: "last block within 24 hours", block: 6, want: PlanBlock{Day: 2, StartMinute: 720, EndMinute: 1080, Place: "saltpans", Source: "commitment"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := fixture()
			before := clone(in)
			got, events, rej := Apply(in, Action{Type: "commit_to", Actor: "maren", Place: "saltpans", Block: tt.block})
			if rej != nil {
				t.Fatalf("rejected: %+v", *rej)
			}
			if plans := got.Plans["maren"]; !reflect.DeepEqual(plans, []PlanBlock{tt.want}) {
				t.Errorf("plans = %+v, want %+v", plans, tt.want)
			}
			if len(events) != 1 || events[0].Type != "committed" || events[0].Payload["place"] != "saltpans" {
				t.Errorf("events = %+v, want one committed to the saltpans", events)
			}
			if !reflect.DeepEqual(in, before) {
				t.Error("Apply wrote to its input")
			}
		})
	}
}

func TestCommitToRejections(t *testing.T) {
	commit := func(place PlaceID, block int) Action {
		return Action{Type: "commit_to", Actor: "maren", Place: place, Block: block}
	}
	committed := func(s *State) {
		s.Plans["maren"] = []PlanBlock{{Day: 1, StartMinute: 1080, EndMinute: 1440, Place: "relay_hall", Source: "commitment"}}
	}
	tests := []struct {
		name         string
		mutate       func(s *State)
		action       Action
		code         RejectionCode
		precondition string
	}{
		{name: "unknown place", action: commit("moon", 3), code: "UNKNOWN_ENTITY"},
		{name: "current block", action: commit("saltpans", 2), code: "PRECONDITION_FAILED", precondition: "future_block"},
		{name: "past block", action: commit("saltpans", 1), code: "PRECONDITION_FAILED", precondition: "future_block"},
		{name: "beyond 24 hours", action: commit("saltpans", 7), code: "PRECONDITION_FAILED", precondition: "future_block"},
		{name: "block already committed", mutate: committed, action: commit("saltpans", 3), code: "PRECONDITION_FAILED", precondition: "free_block"},
		{name: "player commits", action: Action{Type: "commit_to", Actor: Player, Place: "saltpans", Block: 3}, code: "NOT_ALLOWED_FOR_ACTOR"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := fixture()
			if tt.mutate != nil {
				tt.mutate(&s)
			}
			before := clone(s)
			got, events, rej := Apply(s, tt.action)
			if rej == nil {
				t.Fatalf("applied, want rejection %s", tt.code)
			}
			if rej.Code != tt.code || rej.Precondition != tt.precondition {
				t.Errorf("rejection = %+v, want {%s %s}", *rej, tt.code, tt.precondition)
			}
			if events != nil || !reflect.DeepEqual(got, before) {
				t.Errorf("rejection changed the state or emitted %v", events)
			}
		})
	}
}

func TestCommitToReplacesTheScheduledBlock(t *testing.T) {
	s := fixture()
	evening := PlanBlock{Day: 1, StartMinute: 1080, EndMinute: 1440, Place: "relay_hall", Source: "schedule"}
	night := PlanBlock{Day: 2, StartMinute: 0, EndMinute: 360, Place: "relay_hall", Source: "schedule"}
	// Same day and same start as the commitment, but not both: they stay.
	noon := PlanBlock{Day: 1, StartMinute: 720, EndMinute: 1080, Place: "relay_hall", Source: "schedule"}
	nextEvening := PlanBlock{Day: 2, StartMinute: 1080, EndMinute: 1440, Place: "relay_hall", Source: "schedule"}
	// The plan has spare capacity, so an append that reused the input's
	// array would show in backing.
	var backing [6]PlanBlock
	backing[0], backing[1], backing[2], backing[3] = evening, night, noon, nextEvening
	s.Plans["maren"] = backing[:4]
	got, _, rej := Apply(s, Action{Type: "commit_to", Actor: "maren", Place: "saltpans", Block: 3})
	if rej != nil {
		t.Fatalf("a scheduled block refused a commitment: %+v", *rej)
	}
	want := []PlanBlock{night, noon, nextEvening, {Day: 1, StartMinute: 1080, EndMinute: 1440, Place: "saltpans", Source: "commitment"}}
	if !reflect.DeepEqual(got.Plans["maren"], want) {
		t.Errorf("plans = %+v, want %+v", got.Plans["maren"], want)
	}
	if backing != [6]PlanBlock{evening, night, noon, nextEvening} {
		t.Errorf("Apply wrote to the input plan: %+v", backing)
	}
}

func TestWait(t *testing.T) {
	for blocks, minute := range map[int]int{1: 1080, 2: 1440} {
		in := fixture()
		before := clone(in)
		got, events, rej := Apply(in, Action{Type: "wait", Actor: Player, Blocks: blocks})
		if rej != nil {
			t.Fatalf("%d blocks: rejected %+v", blocks, *rej)
		}
		if got.Minute != minute {
			t.Errorf("%d blocks: clock at %d, want the boundary %d", blocks, got.Minute, minute)
		}
		want := Event{Type: "wait_requested", Actor: Player, Place: "relay_hall", Minute: 720,
			Payload: map[string]string{"blocks": strconv.Itoa(blocks)}}
		if len(events) != 1+blocks || !reflect.DeepEqual(events[0], want) ||
			slices.ContainsFunc(events[1:], func(e Event) bool { return e.Type != "block_started" }) {
			t.Errorf("%d blocks: events = %+v, want wait_requested and then one block_started per block", blocks, events)
		}
		if !reflect.DeepEqual(in, before) {
			t.Error("Apply wrote to its input")
		}
	}
}

func TestWaitFromMidBlockStopsAtTheNextBoundary(t *testing.T) {
	s := fixture()
	s.Minute = 800 // 13:20, inside block 2
	got, _, rej := Apply(s, Action{Type: "wait", Actor: Player, Blocks: 1})
	if rej != nil || got.Minute != 1080 {
		t.Errorf("clock = %d (rejection %+v), want the boundary 1080", got.Minute, rej)
	}
}

func TestWaitRejections(t *testing.T) {
	tests := []struct {
		name         string
		action       Action
		code         RejectionCode
		precondition string
	}{
		{name: "no blocks", action: Action{Type: "wait", Actor: Player, Blocks: 0}, code: "PRECONDITION_FAILED", precondition: "blocks"},
		{name: "three blocks", action: Action{Type: "wait", Actor: Player, Blocks: 3}, code: "PRECONDITION_FAILED", precondition: "blocks"},
		{name: "a character waits", action: Action{Type: "wait", Actor: "maren", Blocks: 1}, code: "NOT_ALLOWED_FOR_ACTOR"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, events, rej := Apply(fixture(), tt.action)
			if rej == nil || rej.Code != tt.code || rej.Precondition != tt.precondition || events != nil {
				t.Errorf("rejection = %+v, events %v; want {%s %s} and no events", rej, events, tt.code, tt.precondition)
			}
		})
	}
}

func TestCommitToAndWaitSchema(t *testing.T) {
	commit := branches(parseSchema(t, DecisionSchema(fixture(), "maren")))["commit_to"]
	if got := commit.Properties["block"].ranges(); !reflect.DeepEqual(got, [][2]int{{3, 6}}) {
		t.Errorf("commit_to block = %v, want 3 to 6", got)
	}
	wait := branches(parseSchema(t, DecisionSchema(fixture(), Player)))["wait"]
	if got := wait.Properties["blocks"].ranges(); !reflect.DeepEqual(got, [][2]int{{1, 2}}) {
		t.Errorf("wait blocks = %v, want 1 to 2", got)
	}
}
