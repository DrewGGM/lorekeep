package world

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
)

const (
	actAdjustTrust ActionType = "adjust_trust"
	actShareFact   ActionType = "share_fact"

	evTrustAdjusted EventType = "trust_adjusted"
	evFactShared    EventType = "fact_shared"

	rejLimitExceeded RejectionCode = "LIMIT_EXCEEDED"

	preMagnitude   = "magnitude"
	preParticipant = "participant"
	preKnows       = "knows"
	preReveal      = "reveal"
	payloadDelta   = "delta"
	payloadTrust   = "trust"

	maxTrustStep = 10
)

// BeginTurn opens a turn: who takes part, and no trust adjusted yet.
func (s State) BeginTurn(turnID string, participants []EntityID) State {
	s.Turn = TurnScope{ID: turnID, Participants: map[EntityID]bool{}, TrustAdjusted: map[EntityID]bool{}}
	for _, id := range participants {
		s.Turn.Participants[id] = true
	}
	return s
}

// LoreRef is what the engine needs of a lore entry: who knows it at the
// start and the condition, in the rule grammar, under which a knower may
// share it. An empty Reveal never holds it back.
type LoreRef struct {
	ID      LoreID
	KnownBy []EntityID
	Reveal  string
}

// AttachLore adds refs to def: each entry, its first knowers and its parsed
// reveal condition. It changes def only if every ref is valid.
func AttachLore(def *Definition, refs []LoreRef) error {
	reveal, err := checkLoreRefs(def, refs)
	if err != nil {
		return err
	}
	if def.Lore == nil {
		def.Lore = map[LoreID]bool{}
	}
	if def.KnownBy == nil {
		def.KnownBy = map[LoreID][]EntityID{}
	}
	for _, r := range refs {
		def.Lore[r.ID] = true
		def.KnownBy[r.ID] = slices.Clone(r.KnownBy)
	}
	if def.Reveal == nil {
		def.Reveal = map[LoreID]Predicate{}
	}
	maps.Copy(def.Reveal, reveal)
	return nil
}

// checkLoreRefs returns the parsed reveal conditions of refs, or every
// problem found in them.
func checkLoreRefs(def *Definition, refs []LoreRef) (map[LoreID]Predicate, error) {
	reveal := map[LoreID]Predicate{}
	seen := map[LoreID]bool{}
	var problems []error
	for _, r := range refs {
		if def.Lore[r.ID] || seen[r.ID] {
			problems = append(problems, fmt.Errorf("lore %s: defined twice", r.ID))
		}
		seen[r.ID] = true
		for _, who := range r.KnownBy {
			if _, ok := def.Characters[who]; !ok {
				problems = append(problems, fmt.Errorf("lore %s: known_by names unknown character %s", r.ID, who))
			}
		}
		if r.Reveal == "" {
			continue
		}
		p, err := ParsePredicate(r.Reveal)
		if err != nil {
			problems = append(problems, fmt.Errorf("lore %s: reveal: %w", r.ID, err))
		}
		reveal[r.ID] = p
	}
	return reveal, errors.Join(problems...)
}

// CanReveal reports whether actor knows id and its reveal condition holds
// with self bound to actor.
func CanReveal(s State, actor EntityID, id LoreID) bool {
	if !s.Knows[actor][id] {
		return false
	}
	p, ok := s.World.Reveal[id]
	return !ok || p.Eval(s, Bindings{Self: actor, Actor: actor})
}

func applyAdjustTrust(s State, a Action) (State, []Event, *Rejection) {
	if !s.isEntity(a.Target) {
		return s, nil, &Rejection{Code: rejUnknownEntity}
	}
	if a.Delta == 0 || a.Delta < -maxTrustStep || a.Delta > maxTrustStep {
		return s, nil, &Rejection{Code: rejPrecondition, Precondition: preMagnitude}
	}
	if a.Target == a.Actor || !s.Turn.Participants[a.Target] {
		return s, nil, &Rejection{Code: rejPrecondition, Precondition: preParticipant}
	}
	if s.Turn.TrustAdjusted[a.Target] {
		return s, nil, &Rejection{Code: rejLimitExceeded}
	}
	edge := Edge{Src: a.Actor, Dst: a.Target}
	w := min(max(s.Trust[edge]+a.Delta, minTrust), maxTrust)
	s.Trust = maps.Clone(s.Trust)
	s.Trust[edge] = w
	s.Turn.TrustAdjusted = maps.Clone(s.Turn.TrustAdjusted)
	s.Turn.TrustAdjusted[a.Target] = true
	return s, []Event{{Type: evTrustAdjusted, Actor: a.Actor, Place: s.Positions[a.Actor], Minute: s.Minute,
		Payload: map[string]string{payloadTo: string(a.Target), payloadDelta: strconv.Itoa(a.Delta), payloadTrust: strconv.Itoa(w)}}}, nil
}

func applyShareFact(s State, a Action) (State, []Event, *Rejection) {
	if !s.World.Lore[a.Lore] || !s.isEntity(a.To) {
		return s, nil, &Rejection{Code: rejUnknownEntity}
	}
	if !s.Knows[a.Actor][a.Lore] {
		return s, nil, &Rejection{Code: rejPrecondition, Precondition: preKnows}
	}
	if !CanReveal(s, a.Actor, a.Lore) {
		return s, nil, &Rejection{Code: rejPrecondition, Precondition: preReveal}
	}
	here := s.Positions[a.Actor]
	if a.To == a.Actor || s.Positions[a.To] != here {
		return s, nil, &Rejection{Code: rejPrecondition, Precondition: preRecipientHere}
	}
	s.Knows = maps.Clone(s.Knows)
	known := maps.Clone(s.Knows[a.To])
	if known == nil {
		known = map[LoreID]bool{}
	}
	known[a.Lore] = true
	s.Knows[a.To] = known
	return s, []Event{{Type: evFactShared, Actor: a.Actor, Place: here, Minute: s.Minute,
		Payload: map[string]string{payloadLore: string(a.Lore), payloadTo: string(a.To)}}}, nil
}

func turnParticipants(s State, actor EntityID) []string {
	var ids []string
	for id := range s.Turn.Participants {
		if id != actor && s.isEntity(id) {
			ids = append(ids, string(id))
		}
	}
	slices.Sort(ids)
	return ids
}

// trustStep leaves out 0, which Apply refuses as no adjustment at all.
func trustStep(State, EntityID) []intRange {
	return []intRange{{lo: -maxTrustStep, hi: -1}, {lo: 1, hi: maxTrustStep}}
}

func revealableLore(s State, actor EntityID) []string {
	var ids []string
	for id := range s.Knows[actor] {
		if CanReveal(s, actor, id) {
			ids = append(ids, string(id))
		}
	}
	slices.Sort(ids)
	return ids
}
