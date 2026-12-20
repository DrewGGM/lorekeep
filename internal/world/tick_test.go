package world

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
)

func TestTideBlocks(t *testing.T) {
	tests := []struct {
		minute int
		block  int
		tide   Tide
	}{
		{minute: 0, block: 0, tide: TideHigh},
		{minute: 359, block: 0, tide: TideHigh},
		{minute: 360, block: 1, tide: TideLow},
		{minute: 720, block: 2, tide: TideHigh},
		{minute: 1080, block: 3, tide: TideLow},
		{minute: 1439, block: 3, tide: TideLow},
		{minute: 1440, block: 0, tide: TideHigh},
		{minute: 1440 + 400, block: 1, tide: TideLow},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.minute), func(t *testing.T) {
			if got := TideBlockAt(tt.minute); got != tt.block {
				t.Errorf("TideBlockAt = %d, want %d", got, tt.block)
			}
			if got := TideAt(tt.minute); got != tt.tide {
				t.Errorf("TideAt = %s, want %s", got, tt.tide)
			}
		})
	}
}

// planFixture gives maren a schedule for block 3 of day 1 and nell a
// commitment and a schedule for it, the commitment listed first so that
// taking the last block of the slot would pick the wrong one.
func planFixture() State {
	s := fixture()
	s.Plans["maren"] = []PlanBlock{{Day: 1, StartMinute: 1080, EndMinute: 1440, Place: "causeway_head", Source: "schedule"}}
	s.Plans["nell"] = []PlanBlock{
		{Day: 1, StartMinute: 1080, EndMinute: 1440, Place: "saltpans", Source: "commitment"},
		{Day: 1, StartMinute: 1080, EndMinute: 1440, Place: "relay_hall", Source: "schedule"},
	}
	return s
}

func TestTickMovesCharactersAtTheBoundary(t *testing.T) {
	in := planFixture()
	before := clone(in)
	got, events := Tick(in, 360)
	if got.Minute != 1080 {
		t.Errorf("clock = %d, want 1080", got.Minute)
	}
	if got.Positions["maren"] != "causeway_head" || got.Positions["nell"] != "saltpans" || got.Positions[Player] != "relay_hall" {
		t.Errorf("positions = %v, want maren at her schedule, nell at her commitment, the player unmoved", got.Positions)
	}
	want := []Event{
		{Type: "block_started", Minute: 1080, Payload: map[string]string{"block": "3"}},
		{Type: "departed", Actor: "maren", Place: "relay_hall", Minute: 1080, Payload: map[string]string{"to": "causeway_head"}},
		{Type: "arrived", Actor: "maren", Place: "causeway_head", Minute: 1080, Payload: map[string]string{"from": "relay_hall"}},
		{Type: "departed", Actor: "nell", Place: "causeway_head", Minute: 1080, Payload: map[string]string{"to": "saltpans"}},
		{Type: "arrived", Actor: "nell", Place: "saltpans", Minute: 1080, Payload: map[string]string{"from": "causeway_head"}},
	}
	if !reflect.DeepEqual(events, want) {
		t.Errorf("events = %+v\nwant %+v", events, want)
	}
	if !reflect.DeepEqual(in, before) {
		t.Error("Tick wrote to its input")
	}
	if err := CheckInvariants(got); err != nil {
		t.Error(err)
	}
}

func TestTickWithinABlockOnlyMovesTheClock(t *testing.T) {
	for _, minutes := range []int{10, 359} {
		got, events := Tick(planFixture(), minutes)
		if got.Minute != 720+minutes || events != nil || !reflect.DeepEqual(got.Positions, planFixture().Positions) {
			t.Errorf("Tick(%d): clock %d, events %v, positions %v; want only the clock moved", minutes, got.Minute, events, got.Positions)
		}
	}
	for _, minutes := range []int{0, -10} {
		if got, events := Tick(planFixture(), minutes); got.Minute != 720 || events != nil {
			t.Errorf("Tick(%d): clock %d, events %v; want nothing changed", minutes, got.Minute, events)
		}
	}
}

func TestTickCrossesSeveralBoundaries(t *testing.T) {
	s := planFixture()
	// Day 2 starts at minute 1440, block 0 of the day.
	s.Plans["maren"] = append(s.Plans["maren"], PlanBlock{Day: 2, StartMinute: 0, EndMinute: 360, Place: "saltpans", Source: "schedule"})
	got, events := Tick(s, 2*360)
	var blocks []string
	for _, e := range events {
		if e.Type == "block_started" {
			blocks = append(blocks, e.Payload["block"])
		}
	}
	if got.Minute != 1440 || !slices.Equal(blocks, []string{"3", "4"}) {
		t.Errorf("clock %d, blocks started %v; want 1440 and blocks 3 and 4", got.Minute, blocks)
	}
	last := events[len(events)-2:]
	want := []Event{
		{Type: "departed", Actor: "maren", Place: "causeway_head", Minute: 1440, Payload: map[string]string{"to": "saltpans"}},
		{Type: "arrived", Actor: "maren", Place: "saltpans", Minute: 1440, Payload: map[string]string{"from": "causeway_head"}},
	}
	if !reflect.DeepEqual(last, want) || got.Positions["maren"] != "saltpans" {
		t.Errorf("events at the day's start = %+v, want maren moved to her day-2 schedule", last)
	}
}

func TestTickLeavesACharacterTheTideShutsOut(t *testing.T) {
	s := planFixture()
	s.World.Rules.Access = map[PlaceID]Predicate{"saltpans": mustParse(t, "tide(low)")}
	// Block 2 of day 2 is high water.
	s.Plans["maren"] = []PlanBlock{{Day: 2, StartMinute: 720, EndMinute: 1080, Place: "saltpans", Source: "commitment"}}
	s.Plans["nell"] = nil
	got, _ := Tick(s, 1440)
	if got.Positions["maren"] != "relay_hall" {
		t.Errorf("maren is at %s, want her kept out of the saltpans at high water", got.Positions["maren"])
	}
}

func TestTickRunsTriggers(t *testing.T) {
	s := planFixture()
	s.World.Rules.Triggers = []Trigger{{Event: "arrived", Actor: "nell", SetFlag: "nell_at_the_pans"}}
	in := clone(s)
	got, _ := Tick(s, 360)
	if got.Flags["nell_at_the_pans"] != flagSet {
		t.Errorf("flags = %v, want the trigger on nell's arrival set", got.Flags)
	}
	if !reflect.DeepEqual(s, in) {
		t.Error("Tick wrote to its input")
	}
}

// accessFixture locks a workshop behind the key, as world bible §3 does, and
// the saltpans to low water plus the key, which the bible does not, so the
// tests see characters keep only the tide terms. The clock is at 07:00 of
// day 1, low water.
func accessFixture(t *testing.T) State {
	s := fixture()
	s.World.Places["workshop"] = Place{ID: "workshop", Name: "workshop", Adjacent: []PlaceID{"relay_hall"}}
	hall := s.World.Places["relay_hall"]
	hall.Adjacent = append(slices.Clone(hall.Adjacent), "workshop")
	s.World.Places["relay_hall"] = hall
	s.World.Rules.Access = map[PlaceID]Predicate{
		"saltpans": mustParse(t, "holds(player, workshop_key) and tide(low)"),
		"workshop": mustParse(t, "holds(player, workshop_key)"),
	}
	s.Positions["nell"] = "causeway_head"
	s.Positions[Player] = "relay_hall"
	s.Minute = 7 * 60
	return s
}

func TestMoveAccess(t *testing.T) {
	high := func(s *State) { s.Minute = 12 * 60 }
	key := func(s *State) { s.Holders["workshop_key"] = Holder{Entity: Player} }
	tests := []struct {
		name   string
		mutate func(s *State)
		action Action
		ok     bool
	}{
		{name: "character to the saltpans at low water without the key", action: Action{Type: "move_to", Actor: "nell", Place: "saltpans"}, ok: true},
		{name: "character to the saltpans at high water", mutate: high, action: Action{Type: "move_to", Actor: "nell", Place: "saltpans"}},
		{name: "player to the saltpans at high water with the key", mutate: func(s *State) {
			high(s)
			key(s)
			s.Positions[Player] = "causeway_head"
		}, action: Action{Type: "move_to", Actor: Player, Place: "saltpans"}},
		{name: "player to the saltpans at low water with the key", mutate: func(s *State) {
			key(s)
			s.Positions[Player] = "causeway_head"
		}, action: Action{Type: "move_to", Actor: Player, Place: "saltpans"}, ok: true},
		{name: "player into the workshop without the key", action: Action{Type: "move_to", Actor: Player, Place: "workshop"}},
		{name: "player into the workshop with the key", mutate: key, action: Action{Type: "move_to", Actor: Player, Place: "workshop"}, ok: true},
		{name: "character into the workshop without the key", action: Action{Type: "move_to", Actor: "maren", Place: "workshop"}, ok: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := accessFixture(t)
			if tt.mutate != nil {
				tt.mutate(&s)
			}
			_, _, rej := Apply(s, tt.action)
			if tt.ok && rej != nil {
				t.Errorf("rejected %+v, want the move applied", *rej)
			}
			if !tt.ok && (rej == nil || rej.Code != "PRECONDITION_FAILED" || rej.Precondition != "place_access") {
				t.Errorf("rejection = %+v, want PRECONDITION_FAILED place_access", rej)
			}
		})
	}
}

func TestPerceivers(t *testing.T) {
	s := fixture()
	s.Positions["nell"] = "relay_hall"
	tests := []struct {
		name  string
		event Event
		want  []EntityID
	}{
		{name: "everyone in the place", event: Event{Type: "item_given", Actor: "maren", Place: "relay_hall"}, want: []EntityID{"maren", "nell", Player}},
		{name: "actor who has just left", event: Event{Type: "departed", Actor: "maren", Place: "saltpans"}, want: []EntityID{"maren"}},
		{name: "nobody in an empty place", event: Event{Type: "farewell", Place: "saltpans"}, want: nil},
		{name: "block_started has no place and no perceivers", event: Event{Type: "block_started"}, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Perceivers(s, tt.event); !slices.Equal(got, tt.want) {
				t.Errorf("Perceivers = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMoveAccessSchemaOffersOnlyEnterablePlaces(t *testing.T) {
	s := accessFixture(t)
	s.Minute = 12 * 60 // high water
	s.Positions["nell"] = "causeway_head"
	if got := branches(parseSchema(t, DecisionSchema(s, "nell")))["move_to"].Properties["place_id"].Enum; !slices.Equal(got, []string{"relay_hall"}) {
		t.Errorf("nell at high water may move to %v, want only relay_hall", got)
	}
	if got := branches(parseSchema(t, DecisionSchema(s, Player)))["move_to"].Properties["place_id"].Enum; slices.Contains(got, "workshop") {
		t.Errorf("player without the key may move to %v, want the workshop left out", got)
	}
}
