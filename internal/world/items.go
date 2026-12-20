package world

import (
	"maps"
	"slices"
)

const (
	actGiveItem ActionType = "give_item"
	actTakeItem ActionType = "take_item"

	evItemGiven EventType = "item_given"
	evItemTaken EventType = "item_taken"

	preHolds         = "holds"
	preRecipientHere = "recipient_here"
	preItemHere      = "item_here"
	preTakeable      = "takeable"
	payloadItem      = "item"
)

func applyGiveItem(s State, a Action) (State, []Event, *Rejection) {
	if _, ok := s.World.Items[a.Item]; !ok || !s.isEntity(a.To) {
		return s, nil, &Rejection{Code: rejUnknownEntity}
	}
	if s.Holders[a.Item] != (Holder{Entity: a.Actor}) {
		return s, nil, &Rejection{Code: rejPrecondition, Precondition: preHolds}
	}
	here := s.Positions[a.Actor]
	if a.To == a.Actor || s.Positions[a.To] != here {
		return s, nil, &Rejection{Code: rejPrecondition, Precondition: preRecipientHere}
	}
	if rule, ok := s.World.Rules.Give[a.Item]; ok && a.Actor != Player &&
		!rule.Eval(s, Bindings{Self: a.Actor, Actor: a.Actor, Recipient: a.To}) {
		return s, nil, &Rejection{Code: rejPrecondition, Precondition: preGiveRule}
	}
	s.Holders = maps.Clone(s.Holders)
	s.Holders[a.Item] = Holder{Entity: a.To}
	return s, []Event{{Type: evItemGiven, Actor: a.Actor, Place: here, Minute: s.Minute,
		Payload: map[string]string{payloadItem: string(a.Item), payloadTo: string(a.To)}}}, nil
}

func applyTakeItem(s State, a Action) (State, []Event, *Rejection) {
	item, ok := s.World.Items[a.Item]
	if !ok {
		return s, nil, &Rejection{Code: rejUnknownEntity}
	}
	here := s.Positions[a.Actor]
	if s.Holders[a.Item] != (Holder{Place: here}) {
		return s, nil, &Rejection{Code: rejPrecondition, Precondition: preItemHere}
	}
	if !item.Takeable {
		return s, nil, &Rejection{Code: rejPrecondition, Precondition: preTakeable}
	}
	s.Holders = maps.Clone(s.Holders)
	s.Holders[a.Item] = Holder{Entity: a.Actor}
	return s, []Event{{Type: evItemTaken, Actor: a.Actor, Place: here, Minute: s.Minute,
		Payload: map[string]string{payloadItem: string(a.Item)}}}, nil
}

func heldItems(s State, actor EntityID) []string {
	var ids []string
	for id, h := range s.Holders {
		if h == (Holder{Entity: actor}) {
			ids = append(ids, string(id))
		}
	}
	slices.Sort(ids)
	return ids
}

func takeableItems(s State, actor EntityID) []string {
	here := Holder{Place: s.Positions[actor]}
	var ids []string
	for id, h := range s.Holders {
		if h == here && s.World.Items[id].Takeable {
			ids = append(ids, string(id))
		}
	}
	slices.Sort(ids)
	return ids
}

// othersHere lists the entities other than actor in actor's place, the
// player included: the recipients of give_item and share_fact.
func othersHere(s State, actor EntityID) []string {
	var ids []string
	for id, p := range s.Positions {
		if id != actor && p == s.Positions[actor] {
			ids = append(ids, string(id))
		}
	}
	slices.Sort(ids)
	return ids
}
