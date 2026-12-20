// Package mind runs the turn cycle: it assembles context, talks to the model,
// applies the decision through the rules engine and persists the outcome.
package mind

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"

	"lorekeep/internal/session"
	"lorekeep/internal/world"
)

// Holder kinds and edge types as the session schema names them.
const (
	holderPlace     = "place"
	holderCharacter = "character"
	holderPlayer    = "player"
	edgeTrust       = "trust"
	edgeKnows       = "knows"
)

// SaveState persists s and the events that produced it within tx, so a turn's
// state and events commit or roll back together. This is the only caller of
// session.SaveWorld (FF-9).
func SaveState(tx *sql.Tx, s world.State, events []world.Event, turnID string) error {
	if err := session.SaveWorld(tx, toRows(s)); err != nil {
		return err
	}
	rows := make([]session.EventRow, len(events))
	for i, e := range events {
		payload := []byte("{}")
		if len(e.Payload) > 0 {
			// A map of strings always marshals.
			payload, _ = json.Marshal(e.Payload)
		}
		rows[i] = session.EventRow{
			Minute: e.Minute, Type: string(e.Type), Actor: string(e.Actor),
			Place: string(e.Place), Payload: string(payload),
		}
	}
	return session.AppendEvents(tx, turnID, rows)
}

// LoadState reads the state of a session whose world is def. The turn scope
// is left empty: it lives only while a turn runs.
func LoadState(tx *sql.Tx, def *world.Definition) (world.State, error) {
	rows, err := session.LoadWorld(tx)
	if err != nil {
		return world.State{}, err
	}
	s := world.State{
		World:     def,
		Minute:    rows.Minute,
		Positions: map[world.EntityID]world.PlaceID{},
		Holders:   map[world.ItemID]world.Holder{},
		Flags:     map[string]string{},
		Trust:     map[world.Edge]int{},
		Knows:     map[world.EntityID]map[world.LoreID]bool{},
		Plans:     map[world.EntityID][]world.PlanBlock{},
	}
	for _, c := range rows.Characters {
		s.Positions[world.EntityID(c.ID)] = world.PlaceID(c.Place)
	}
	for _, it := range rows.Items {
		h := world.Holder{Entity: world.EntityID(it.HolderID)}
		if it.HolderKind == holderPlace {
			h = world.Holder{Place: world.PlaceID(it.HolderID)}
		}
		s.Holders[world.ItemID(it.ID)] = h
	}
	for _, f := range rows.Flags {
		s.Flags[f.Key] = f.Value
	}
	loadEdges(&s, rows.Edges)
	for _, p := range rows.Plans {
		id := world.EntityID(p.CharacterID)
		s.Plans[id] = append(s.Plans[id], world.PlanBlock{
			Day: p.Day, StartMinute: p.StartMinute, EndMinute: p.EndMinute,
			Place: world.PlaceID(p.Place), Activity: p.Activity, Source: p.Source,
		})
	}
	return s, nil
}

// loadEdges fills trust and knowledge; kin and role edges are not part of
// world.State.
func loadEdges(s *world.State, edges []session.EdgeRow) {
	for _, e := range edges {
		src := world.EntityID(e.Src)
		switch e.Type {
		case edgeTrust:
			s.Trust[world.Edge{Src: src, Dst: world.EntityID(e.Dst)}] = e.Weight
		case edgeKnows:
			if s.Knows[src] == nil {
				s.Knows[src] = map[world.LoreID]bool{}
			}
			s.Knows[src][world.LoreID(e.Dst)] = true
		}
	}
}

// toRows flattens s. Map iteration is sorted so the same state always gives
// the same rows.
func toRows(s world.State) session.WorldRows {
	rows := session.WorldRows{Minute: s.Minute}
	for _, id := range slices.Sorted(maps.Keys(s.Positions)) {
		rows.Characters = append(rows.Characters, session.CharacterRow{ID: string(id), Place: string(s.Positions[id])})
	}
	for _, id := range slices.Sorted(maps.Keys(s.Holders)) {
		rows.Items = append(rows.Items, itemRow(id, s.Holders[id]))
	}
	for _, k := range slices.Sorted(maps.Keys(s.Flags)) {
		rows.Flags = append(rows.Flags, session.FlagRow{Key: k, Value: s.Flags[k]})
	}
	rows.Edges = edgeRows(s)
	for _, id := range slices.Sorted(maps.Keys(s.Plans)) {
		for _, b := range s.Plans[id] {
			rows.Plans = append(rows.Plans, session.PlanRow{
				CharacterID: string(id), Day: b.Day, StartMinute: b.StartMinute, EndMinute: b.EndMinute,
				Place: string(b.Place), Activity: b.Activity, Source: b.Source,
			})
		}
	}
	return rows
}

func itemRow(id world.ItemID, h world.Holder) session.ItemRow {
	switch {
	case h.Place != "":
		return session.ItemRow{ID: string(id), HolderKind: holderPlace, HolderID: string(h.Place)}
	case h.Entity == world.Player:
		return session.ItemRow{ID: string(id), HolderKind: holderPlayer, HolderID: string(h.Entity)}
	default:
		return session.ItemRow{ID: string(id), HolderKind: holderCharacter, HolderID: string(h.Entity)}
	}
}

// edgeRows records the current minute as since_minute; SaveWorld keeps the
// stored one for an edge that already exists. The kin and role bonds of
// the world go in too, so the graph can read them (Q-24); they never change.
func edgeRows(s world.State) []session.EdgeRow {
	var out []session.EdgeRow
	for _, b := range s.World.Bonds {
		out = append(out, session.EdgeRow{
			Src: string(b.From), Dst: b.To, Type: b.Kind, Label: b.Label, SinceMinute: s.Minute,
		})
	}
	for _, e := range slices.SortedFunc(maps.Keys(s.Trust), compareEdges) {
		out = append(out, session.EdgeRow{
			Src: string(e.Src), Dst: string(e.Dst), Type: edgeTrust, Weight: s.Trust[e], SinceMinute: s.Minute,
		})
	}
	for _, who := range slices.Sorted(maps.Keys(s.Knows)) {
		for _, lore := range slices.Sorted(maps.Keys(s.Knows[who])) {
			if s.Knows[who][lore] {
				out = append(out, session.EdgeRow{Src: string(who), Dst: string(lore), Type: edgeKnows, SinceMinute: s.Minute})
			}
		}
	}
	return out
}

func compareEdges(a, b world.Edge) int {
	return cmp.Or(cmp.Compare(a.Src, b.Src), cmp.Compare(a.Dst, b.Dst))
}
