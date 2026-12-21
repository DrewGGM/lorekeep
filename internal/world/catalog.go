package world

import (
	"encoding/json"
	"slices"
)

// actorSet says which kinds of entity may perform an action.
type actorSet uint8

const (
	byCharacter actorSet = 1 << iota
	byPlayer
)

// argSpec is one argument of an action as the decision schema exposes it.
type argSpec struct {
	name string // field name in the decision JSON
	// options lists the identifiers valid for actor in s; an empty list
	// leaves the action out of the schema for that actor.
	options func(s State, actor EntityID) []string
	// bounds, set instead of options, makes the argument an integer in
	// one of the ranges.
	bounds func(s State, actor EntityID) []intRange
}

// intRange is the integers from lo to hi, both included.
type intRange struct{ lo, hi int }

// actionSpec is one entry of the catalog.
type actionSpec struct {
	typ    ActionType
	actors actorSet
	args   []argSpec
	apply  func(s State, a Action) (State, []Event, *Rejection)
}

const (
	actMoveTo          ActionType = "move_to"
	actEndConversation ActionType = "end_conversation"
)

// catalog is the single registry of actions: Apply dispatches through it and
// DecisionSchema is generated from it, so the two cannot drift apart.
var catalog = []actionSpec{
	{
		typ:    actMoveTo,
		actors: byCharacter | byPlayer,
		args:   []argSpec{{name: "place_id", options: adjacentPlaces}},
		apply:  applyMoveTo,
	},
	{
		typ:    actEndConversation,
		actors: byCharacter,
		apply:  applyEndConversation,
	},
	{
		typ:    actGiveItem,
		actors: byCharacter | byPlayer,
		args:   []argSpec{{name: "item_id", options: heldItems}, {name: "to", options: othersHere}},
		apply:  applyGiveItem,
	},
	{
		typ:    actTakeItem,
		actors: byCharacter | byPlayer,
		args:   []argSpec{{name: "item_id", options: takeableItems}},
		apply:  applyTakeItem,
	},
	{
		typ:    actAdjustTrust,
		actors: byCharacter,
		args:   []argSpec{{name: "target_id", options: turnParticipants}, {name: "delta", bounds: trustStep}},
		apply:  applyAdjustTrust,
	},
	{
		typ:    actShareFact,
		actors: byCharacter,
		args:   []argSpec{{name: "lore_id", options: revealableLore}, {name: "to", options: othersHere}},
		apply:  applyShareFact,
	},
	{
		typ:    actCommitTo,
		actors: byCharacter,
		args:   []argSpec{{name: "place_id", options: allPlaces}, {name: "block", bounds: futureBlocks}},
		apply:  applyCommitTo,
	},
	{
		typ:    actWait,
		actors: byPlayer,
		args:   []argSpec{{name: "blocks", bounds: waitBlocks}},
		apply:  applyWait,
	},
}

// moods colour the speech phase only; the engine never reads them.
var moods = []string{"neutral", "warm", "wary", "curious", "annoyed", "afraid"}

// IsMood reports whether m is one of the moods DecisionSchema offers.
func IsMood(m string) bool { return slices.Contains(moods, m) }

const maxActionsPerTurn = 2

func lookup(c []actionSpec, t ActionType) (actionSpec, bool) {
	for _, spec := range c {
		if spec.typ == t {
			return spec, true
		}
	}
	return actionSpec{}, false
}

func (a actorSet) allows(actor EntityID) bool {
	if actor == Player {
		return a&byPlayer != 0
	}
	return a&byCharacter != 0
}

// DecisionSchema returns the JSON schema the model's decision must satisfy
// when actor decides in s: up to two actions of the types actor may perform,
// with each argument limited to the values valid this turn, and a mood.
func DecisionSchema(s State, actor EntityID) json.RawMessage {
	return decisionSchema(catalog, s, actor)
}

type object = map[string]any

const keyType = "type"

func stringEnum(values []string) object {
	return object{keyType: "string", "enum": values}
}

func decisionSchema(c []actionSpec, s State, actor EntityID) json.RawMessage {
	branches := []any{}
	for _, spec := range c {
		if b, ok := spec.branch(s, actor); ok {
			branches = append(branches, b)
		}
	}
	schema := object{
		keyType:                "object",
		"additionalProperties": false,
		"required":             []string{"actions", "mood"},
		"properties": object{
			"actions": object{
				keyType:    "array",
				"minItems": 0,
				"maxItems": maxActionsPerTurn,
				"items":    object{"anyOf": branches},
			},
			"mood": stringEnum(moods),
		},
	}
	// Marshalling maps of strings, slices and ints cannot fail, and map keys
	// are sorted, so the output is byte-identical for equal input.
	raw, _ := json.Marshal(schema)
	return raw
}

// branch is the schema of one action for actor, or false when actor may not
// perform it or one of its arguments has no valid value.
func (spec actionSpec) branch(s State, actor EntityID) (object, bool) {
	if !spec.actors.allows(actor) {
		return nil, false
	}
	props := object{keyType: stringEnum([]string{string(spec.typ)})}
	required := []string{keyType}
	for _, arg := range spec.args {
		field, ok := arg.schema(s, actor)
		if !ok {
			return nil, false
		}
		props[arg.name] = field
		required = append(required, arg.name)
	}
	return object{
		keyType:                "object",
		"additionalProperties": false,
		"required":             required,
		"properties":           props,
	}, true
}

// schema is the argument's schema for actor in s, or false when the
// argument has no valid value.
func (arg argSpec) schema(s State, actor EntityID) (object, bool) {
	if arg.bounds != nil {
		var ranges []any
		for _, r := range arg.bounds(s, actor) {
			ranges = append(ranges, object{keyType: "integer", "minimum": r.lo, "maximum": r.hi})
		}
		if len(ranges) == 1 {
			return ranges[0].(object), true
		}
		return object{"anyOf": ranges}, len(ranges) > 0
	}
	ids := arg.options(s, actor)
	return stringEnum(ids), len(ids) > 0
}

// adjacentPlaces lists the places next to actor that actor may enter now.
func adjacentPlaces(s State, actor EntityID) []string {
	var ids []string
	for _, p := range s.World.Places[s.Positions[actor]].Adjacent {
		if canEnter(s, actor, p) {
			ids = append(ids, string(p))
		}
	}
	return ids
}
