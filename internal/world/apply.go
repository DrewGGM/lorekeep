package world

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const (
	rejUnknownAction RejectionCode = "UNKNOWN_ACTION"
	rejUnknownEntity RejectionCode = "UNKNOWN_ENTITY"
	rejNotAllowed    RejectionCode = "NOT_ALLOWED_FOR_ACTOR"
	rejPrecondition  RejectionCode = "PRECONDITION_FAILED"
)

const (
	evDeparted EventType = "departed"
	evArrived  EventType = "arrived"
	evFarewell EventType = "farewell"
)

const (
	preAdjacent = "adjacent"
	payloadTo   = "to"
	payloadFrom = "from"
	minTrust    = -100
	maxTrust    = 100
)

// Apply validates a against s and, if it passes, returns the new state and
// the events it produced. A rejected action returns s itself and no events.
// Apply never writes to the maps of s; it copies the ones it changes.
func Apply(s State, a Action) (State, []Event, *Rejection) {
	spec, ok := lookup(catalog, a.Type)
	if !ok {
		return s, nil, &Rejection{Code: rejUnknownAction}
	}
	if !s.isEntity(a.Actor) {
		return s, nil, &Rejection{Code: rejUnknownEntity}
	}
	if !spec.actors.allows(a.Actor) {
		return s, nil, &Rejection{Code: rejNotAllowed}
	}
	out, events, rej := spec.apply(s, a)
	if rej != nil {
		return s, nil, rej
	}
	return applyTriggers(out, events), events, nil
}

func applyMoveTo(s State, a Action) (State, []Event, *Rejection) {
	if _, ok := s.World.Places[a.Place]; !ok {
		return s, nil, &Rejection{Code: rejUnknownEntity}
	}
	from := s.Positions[a.Actor]
	if !slices.Contains(s.World.Places[from].Adjacent, a.Place) {
		return s, nil, &Rejection{Code: rejPrecondition, Precondition: preAdjacent}
	}
	if !canEnter(s, a.Actor, a.Place) {
		return s, nil, &Rejection{Code: rejPrecondition, Precondition: prePlaceAccess}
	}
	s.Positions = maps.Clone(s.Positions)
	s.Positions[a.Actor] = a.Place
	return s, []Event{
		{Type: evDeparted, Actor: a.Actor, Place: from, Minute: s.Minute, Payload: map[string]string{payloadTo: string(a.Place)}},
		{Type: evArrived, Actor: a.Actor, Place: a.Place, Minute: s.Minute, Payload: map[string]string{payloadFrom: string(from)}},
	}, nil
}

func applyEndConversation(s State, a Action) (State, []Event, *Rejection) {
	return s, []Event{{Type: evFarewell, Actor: a.Actor, Place: s.Positions[a.Actor], Minute: s.Minute}}, nil
}

func (s State) isEntity(id EntityID) bool {
	_, ok := s.World.Characters[id]
	return ok || id == Player
}

func (s State) isPlace(id PlaceID) bool {
	_, ok := s.World.Places[id]
	return ok
}

// CheckInvariants reports every violation of invariants 1, 2, 3 and 5 of
// architecture section 11. Invariant 4 (the clock never goes back) needs two
// states, so it cannot be checked on one.
func CheckInvariants(s State) error {
	v := holderViolations(s)
	v = append(v, positionViolations(s)...)
	v = append(v, trustViolations(s)...)
	v = append(v, knowsViolations(s)...)
	if len(v) == 0 {
		return nil
	}
	slices.Sort(v)
	return errors.New("world invariants violated: " + strings.Join(v, "; "))
}

// holderViolations checks invariant 1: every item has exactly one holder,
// which is an existing place, character or the player.
func holderViolations(s State) []string {
	var v []string
	for id := range s.World.Items {
		if problem := holderProblem(s, id); problem != "" {
			v = append(v, fmt.Sprintf("item %s %s", id, problem))
		}
	}
	for id := range s.Holders {
		if _, ok := s.World.Items[id]; !ok {
			v = append(v, fmt.Sprintf("holder recorded for unknown item %s", id))
		}
	}
	return v
}

func holderProblem(s State, id ItemID) string {
	h, ok := s.Holders[id]
	switch {
	case !ok:
		return "has no holder"
	case (h.Place == "") == (h.Entity == ""):
		return "does not have exactly one holder"
	case h.Place != "" && !s.isPlace(h.Place):
		return fmt.Sprintf("is held by unknown place %s", h.Place)
	case h.Entity != "" && !s.isEntity(h.Entity):
		return fmt.Sprintf("is held by unknown entity %s", h.Entity)
	}
	return ""
}

// positionViolations checks invariant 2: every character and the player is
// at exactly one existing place.
func positionViolations(s State) []string {
	var v []string
	for _, id := range append(slices.Collect(maps.Keys(s.World.Characters)), Player) {
		p, ok := s.Positions[id]
		if !ok {
			v = append(v, fmt.Sprintf("%s has no place", id))
		} else if !s.isPlace(p) {
			v = append(v, fmt.Sprintf("%s is at unknown place %s", id, p))
		}
	}
	for id := range s.Positions {
		if !s.isEntity(id) {
			v = append(v, fmt.Sprintf("position recorded for unknown entity %s", id))
		}
	}
	return v
}

// trustViolations checks invariant 3: trust stays within [-100, 100].
func trustViolations(s State) []string {
	var v []string
	for e, w := range s.Trust {
		if w < minTrust || w > maxTrust {
			v = append(v, fmt.Sprintf("trust %s->%s is %d", e.Src, e.Dst, w))
		}
	}
	return v
}

// knowsViolations checks invariant 5: every knows edge points to existing
// lore.
func knowsViolations(s State) []string {
	var v []string
	for who, ids := range s.Knows {
		for id := range ids {
			if !s.World.Lore[id] {
				v = append(v, fmt.Sprintf("%s knows unknown lore %s", who, id))
			}
		}
	}
	return v
}
