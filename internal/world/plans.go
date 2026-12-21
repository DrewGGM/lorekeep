package world

import (
	"maps"
	"slices"
	"strconv"
)

const (
	actCommitTo ActionType = "commit_to"
	actWait     ActionType = "wait"

	evCommitted     EventType = "committed"
	evWaitRequested EventType = "wait_requested"

	preFutureBlock = "future_block"
	preFreeBlock   = "free_block"
	preBlocks      = "blocks"
	payloadPlace   = "place"
	payloadBlock   = "block"
	payloadBlocks  = "blocks"

	sourceCommitment = "commitment"
	blocksPerDay     = minutesPerDay / minutesPerBlock
	maxWaitBlocks    = 2
)

// Blocks are numbered from the start of the game: block b covers minutes
// [b*360, (b+1)*360). A commitment names a block in the next 24 hours of
// game time, so it is one of the four blocks after the current one.
func currentBlock(s State) int { return s.Minute / minutesPerBlock }

func applyCommitTo(s State, a Action) (State, []Event, *Rejection) {
	if !s.isPlace(a.Place) {
		return s, nil, &Rejection{Code: rejUnknownEntity}
	}
	now := currentBlock(s)
	if a.Block <= now || a.Block > now+blocksPerDay {
		return s, nil, &Rejection{Code: rejPrecondition, Precondition: preFutureBlock}
	}
	day, start := a.Block/blocksPerDay+1, a.Block%blocksPerDay*minutesPerBlock
	if slices.ContainsFunc(s.Plans[a.Actor], func(b PlanBlock) bool {
		return b.Source == sourceCommitment && b.Day == day && b.StartMinute == start
	}) {
		return s, nil, &Rejection{Code: rejPrecondition, Precondition: preFreeBlock}
	}
	// A commitment replaces the scheduled or replanned block of its slot:
	// a character has one plan block per day and start minute.
	kept := slices.DeleteFunc(slices.Clone(s.Plans[a.Actor]), func(b PlanBlock) bool {
		return b.Day == day && b.StartMinute == start
	})
	s.Plans = maps.Clone(s.Plans)
	s.Plans[a.Actor] = append(kept, PlanBlock{
		Day: day, StartMinute: start, EndMinute: start + minutesPerBlock, Place: a.Place, Source: sourceCommitment,
	})
	return s, []Event{{Type: evCommitted, Actor: a.Actor, Place: s.Positions[a.Actor], Minute: s.Minute,
		Payload: map[string]string{payloadPlace: string(a.Place), payloadBlock: strconv.Itoa(a.Block)}}}, nil
}

// applyWait advances the clock to the a.Blocks-th block boundary ahead
// (AD-3), with the events of that Tick after its own.
func applyWait(s State, a Action) (State, []Event, *Rejection) {
	if a.Blocks < 1 || a.Blocks > maxWaitBlocks {
		return s, nil, &Rejection{Code: rejPrecondition, Precondition: preBlocks}
	}
	events := []Event{{Type: evWaitRequested, Actor: a.Actor, Place: s.Positions[a.Actor], Minute: s.Minute,
		Payload: map[string]string{payloadBlocks: strconv.Itoa(a.Blocks)}}}
	s, ticked := Tick(s, (currentBlock(s)+a.Blocks)*minutesPerBlock-s.Minute)
	return s, append(events, ticked...), nil
}

func allPlaces(s State, _ EntityID) []string {
	ids := make([]string, 0, len(s.World.Places))
	for id := range s.World.Places {
		ids = append(ids, string(id))
	}
	slices.Sort(ids)
	return ids
}

func futureBlocks(s State, _ EntityID) []intRange {
	now := currentBlock(s)
	return []intRange{{lo: now + 1, hi: now + blocksPerDay}}
}

func waitBlocks(State, EntityID) []intRange {
	return []intRange{{lo: 1, hi: maxWaitBlocks}}
}
