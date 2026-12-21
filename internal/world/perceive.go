package world

import (
	"maps"
	"slices"
)

// Perceivers returns, sorted, who perceives e: the entities at e's place in
// s, plus e's actor, who always perceives its own action, including the
// departure from a place it has just left. s must be the state right after
// e (Q-20). An event with no place and no actor, such as block_started, has
// no perceivers.
func Perceivers(s State, e Event) []EntityID {
	var who []EntityID
	for _, id := range slices.Sorted(maps.Keys(s.Positions)) {
		if s.Positions[id] == e.Place || id == e.Actor {
			who = append(who, id)
		}
	}
	return who
}
