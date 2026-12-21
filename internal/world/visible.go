package world

import (
	"slices"
	"strings"
)

// Visible returns what viewer perceives: its place, the other characters
// there, the items it carries, the items lying in the place, and the game
// minute. Lists are sorted by identifier and never nil.
func Visible(s State, viewer EntityID) View {
	here := s.Positions[viewer]
	v := View{
		Minute:       s.Minute,
		Place:        Ref{ID: string(here), Name: s.World.Places[here].Name},
		Characters:   []Ref{},
		Carried:      []Ref{},
		VisibleItems: []Ref{},
	}
	for id, c := range s.World.Characters {
		if id != viewer && s.Positions[id] == here {
			v.Characters = append(v.Characters, Ref{ID: string(id), Name: c.Name})
		}
	}
	for id, item := range s.World.Items {
		ref := Ref{ID: string(id), Name: item.Name}
		switch h := s.Holders[id]; {
		case h.Entity == viewer:
			v.Carried = append(v.Carried, ref)
		case h.Place == here:
			v.VisibleItems = append(v.VisibleItems, ref)
		}
	}
	for _, refs := range [][]Ref{v.Characters, v.Carried, v.VisibleItems} {
		slices.SortFunc(refs, func(a, b Ref) int { return strings.Compare(a.ID, b.ID) })
	}
	return v
}
