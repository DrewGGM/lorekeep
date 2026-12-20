package world

import (
	"maps"
	"slices"
	"strconv"
)

// Tide is the water level of a tide block.
type Tide string

// TideLow and TideHigh are what TideAt returns.
const (
	TideLow  Tide = tideLow
	TideHigh Tide = tideHigh
)

const evBlockStarted EventType = "block_started"

const prePlaceAccess = "place_access"

// TideBlockAt returns the tide block of the day, 0 to 3, that minute falls
// in (world bible §3).
func TideBlockAt(minute int) int { return minute % minutesPerDay / minutesPerBlock }

// TideAt returns the tide at minute: blocks 1 and 3 are low water.
func TideAt(minute int) Tide {
	if lowTide(minute) {
		return TideLow
	}
	return TideHigh
}

// Tick advances the clock by minutes. At every block boundary it crosses,
// it emits block_started and moves each character to the place of its plan
// for the new block, a commitment before the schedule; a character with no
// plan for the block, or whose planned place the tide closes, stays where
// it is. Triggers run on its events as on an applied action's. A count of
// 0 or less changes nothing, since the clock never goes back.
func Tick(s State, minutes int) (State, []Event) {
	if minutes <= 0 {
		return s, nil
	}
	end := s.Minute + minutes
	var events []Event
	for boundary := (currentBlock(s) + 1) * minutesPerBlock; boundary <= end; boundary += minutesPerBlock {
		s.Minute = boundary
		events = append(events, Event{Type: evBlockStarted, Minute: boundary,
			Payload: map[string]string{payloadBlock: strconv.Itoa(currentBlock(s))}})
		var moved []Event
		s, moved = followPlans(s)
		events = append(events, moved...)
	}
	s.Minute = end
	return applyTriggers(s, events), events
}

// followPlans moves every character to its plan for the block that starts
// at s.Minute, in identifier order so the events are deterministic.
func followPlans(s State) (State, []Event) {
	var events []Event
	cloned := false
	day, start := s.Minute/minutesPerDay+1, s.Minute%minutesPerDay
	for _, id := range slices.Sorted(maps.Keys(s.World.Characters)) {
		to, ok := plannedPlace(s.Plans[id], day, start)
		from := s.Positions[id]
		if !ok || to == from || !canEnter(s, id, to) {
			continue
		}
		if !cloned {
			s.Positions = maps.Clone(s.Positions)
			cloned = true
		}
		s.Positions[id] = to
		events = append(events,
			Event{Type: evDeparted, Actor: id, Place: from, Minute: s.Minute, Payload: map[string]string{payloadTo: string(to)}},
			Event{Type: evArrived, Actor: id, Place: to, Minute: s.Minute, Payload: map[string]string{payloadFrom: string(from)}})
	}
	return s, events
}

func plannedPlace(plan []PlanBlock, day, start int) (PlaceID, bool) {
	var place PlaceID
	found := false
	for _, b := range plan {
		if b.Day != day || b.StartMinute != start {
			continue
		}
		if b.Source == sourceCommitment {
			return b.Place, true
		}
		place, found = b.Place, true
	}
	return place, found
}

// canEnter reports whether who may enter place now. The player must meet
// the place's access rule; a character only its tide terms, since
// characters have no locks (Q-5).
func canEnter(s State, who EntityID, place PlaceID) bool {
	rule, ok := s.World.Rules.Access[place]
	if !ok {
		return true
	}
	if who != Player {
		rule = Predicate{terms: slices.DeleteFunc(slices.Clone(rule.terms), func(t term) bool { return t.kind != termTide })}
	}
	return rule.Eval(s, Bindings{Self: who, Actor: who})
}
