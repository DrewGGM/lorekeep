package world

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

const (
	msgUnknownPlace     = "unknown place"
	msgUnknownEntity    = "unknown character or player"
	msgUnknownCharacter = "unknown character"
	msgUnknownItem      = "unknown item"
	msgNotSymmetric     = "adjacency is not symmetric: the other place does not list this one"
	msgTrustRange       = "trust outside [-100, 100]"
	msgBlocks           = "needs one place per tide block, 4 in all"
	msgRequired         = "required"
	msgUnknownEvent     = "not an event the engine emits"
	msgNoStart          = "has no start position"
)

// engineEvents are the event types a trigger can match.
var engineEvents = []EventType{
	evDeparted, evArrived, evFarewell, evItemGiven, evItemTaken, evTrustAdjusted,
	evFactShared, evCommitted, evWaitRequested, evBlockStarted,
}

// Problem is one thing wrong with the world files: the file, the field and
// the value at fault. A warning fails only `world validate --strict`.
type Problem struct {
	File, Field, Value, Message string
	Warning                     bool
}

// String is the problem on one line; an empty field or value is left out.
func (p Problem) String() string {
	parts := []string{"error", p.File}
	if p.Warning {
		parts[0] = "warning"
	}
	if p.Field != "" {
		parts = append(parts, p.Field)
	}
	if p.Value != "" {
		parts = append(parts, strconv.Quote(p.Value))
	}
	return strings.Join(append(parts, p.Message), ": ")
}

// Validate returns every problem of def, sorted by file and field: what
// Load could not build or found twice, a reference to a place, character,
// item, event or lore entry the world does not define, an adjacency that is
// not symmetric, someone with no start position, trust outside [-100, 100],
// a schedule without four blocks and a trigger without event or set_flag. A
// trigger that names lore is checked against def.Lore, so lore must be
// attached first.
func Validate(def *Definition) []Problem {
	v := &validator{def: def, problems: slices.Clone(def.loadProblems)}
	v.places()
	v.start()
	v.holders(itemsFile, "items", def.Start.Holders)
	v.relations()
	v.schedules()
	v.rules()
	v.variants()
	slices.SortFunc(v.problems, func(a, b Problem) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Field, b.Field), cmp.Compare(a.Value, b.Value))
	})
	return v.problems
}

type validator struct {
	def      *Definition
	problems []Problem
}

func (v *validator) add(file, field, value, msg string) {
	v.problems = append(v.problems, Problem{File: file, Field: field, Value: value, Message: msg})
}

func (v *validator) places() {
	for _, id := range slices.Sorted(maps.Keys(v.def.Places)) {
		field := fmt.Sprintf("places[%s].adjacent", id)
		for _, adj := range v.def.Places[id].Adjacent {
			other, ok := v.def.Places[adj]
			switch {
			case !ok:
				v.add(placesFile, field, string(adj), msgUnknownPlace)
			case !slices.Contains(other.Adjacent, id):
				v.add(placesFile, field, string(adj), msgNotSymmetric)
			}
		}
	}
}

func (v *validator) start() {
	v.positions(startFile, "positions", v.def.Start.Positions)
	who := append([]EntityID{Player}, slices.Sorted(maps.Keys(v.def.Characters))...)
	for _, id := range who {
		if _, ok := v.def.Start.Positions[id]; !ok {
			v.add(startFile, "positions."+string(id), "", msgNoStart)
		}
	}
}

func (v *validator) relations() {
	edges := slices.SortedFunc(maps.Keys(v.def.Start.Trust), func(a, b Edge) int {
		return cmp.Or(cmp.Compare(a.Src, b.Src), cmp.Compare(a.Dst, b.Dst))
	})
	entries := make([]TrustEntry, len(edges))
	for i, e := range edges {
		entries[i] = TrustEntry{From: e.Src, To: e.Dst, Value: v.def.Start.Trust[e]}
	}
	v.trust(relationsFile, entries)
	for _, b := range v.def.Bonds {
		section := "kin"
		if b.Kind == bondRole {
			section = "roles"
		}
		field := fmt.Sprintf("%s[%s -> %s]", section, b.From, b.To)
		if !v.isCharacter(b.From) {
			v.add(relationsFile, field, string(b.From), msgUnknownCharacter)
		}
		switch {
		case b.Kind == bondKin && !v.isCharacter(EntityID(b.To)):
			v.add(relationsFile, field, b.To, msgUnknownCharacter)
		case b.Kind == bondRole && !v.isPlace(PlaceID(b.To)):
			v.add(relationsFile, field, b.To, msgUnknownPlace)
		}
	}
}

func (v *validator) schedules() {
	for _, who := range slices.Sorted(maps.Keys(v.def.Schedules)) {
		places := v.def.Schedules[who]
		field := string(who)
		if !v.isCharacter(who) {
			v.add(schedulesFile, field, string(who), msgUnknownCharacter)
		}
		if len(places) != blocksPerDay {
			v.add(schedulesFile, field, strconv.Itoa(len(places)), msgBlocks)
		}
		for i, p := range places {
			if !v.isPlace(p) {
				v.add(schedulesFile, fmt.Sprintf("%s[%d]", who, i), string(p), msgUnknownPlace)
			}
		}
	}
}

func (v *validator) rules() {
	for _, id := range slices.Sorted(maps.Keys(v.def.Rules.Give)) {
		field := "give." + string(id)
		if !v.isItem(id) {
			v.add(rulesFile, field, string(id), msgUnknownItem)
		}
		v.predicate(field, v.def.Rules.Give[id])
	}
	for _, id := range slices.Sorted(maps.Keys(v.def.Rules.Access)) {
		field := "access." + string(id)
		if !v.isPlace(id) {
			v.add(rulesFile, field, string(id), msgUnknownPlace)
		}
		v.predicate(field, v.def.Rules.Access[id])
	}
	for i, t := range v.def.Rules.Triggers {
		v.trigger(fmt.Sprintf("triggers[%d]", i), t)
	}
}

// predicate checks the entities and items p names; a variable stands for
// whoever is bound when the rule is evaluated.
func (v *validator) predicate(field string, p Predicate) {
	for _, t := range p.terms {
		var refs []string
		switch t.kind {
		case termTrust:
			refs = []string{t.a, t.b}
		case termHolds:
			refs = []string{t.a}
			if !v.isItem(ItemID(t.b)) {
				v.add(rulesFile, field, t.b, msgUnknownItem)
			}
		}
		for _, r := range refs {
			if !isVariable(r) && !v.isEntity(EntityID(r)) {
				v.add(rulesFile, field, r, msgUnknownEntity)
			}
		}
	}
}

// trigger checks t. Event and set_flag are required: Trigger matches on
// the first and writes the second (Q-18).
func (v *validator) trigger(field string, t Trigger) {
	switch {
	case t.Event == "":
		v.add(rulesFile, field+".event", "", msgRequired)
	case !slices.Contains(engineEvents, t.Event):
		v.add(rulesFile, field+".event", string(t.Event), msgUnknownEvent)
	}
	if t.SetFlag == "" {
		v.add(rulesFile, field+".set_flag", "", msgRequired)
	}
	v.triggerRefs(field, t)
}

// triggerRefs checks the item, entities and lore entry t matches on.
func (v *validator) triggerRefs(field string, t Trigger) {
	if t.Item != "" && !v.isItem(t.Item) {
		v.add(rulesFile, field+".item", string(t.Item), msgUnknownItem)
	}
	if t.Actor != "" && !v.isEntity(t.Actor) {
		v.add(rulesFile, field+".actor", string(t.Actor), msgUnknownEntity)
	}
	for i, who := range t.To {
		if !v.isEntity(who) {
			v.add(rulesFile, fmt.Sprintf("%s.to[%d]", field, i), string(who), msgUnknownEntity)
		}
	}
	if t.Lore != "" && !v.def.Lore[t.Lore] {
		v.add(rulesFile, field+".lore", string(t.Lore), "unknown lore entry")
	}
}

func (v *validator) variants() {
	for _, name := range slices.Sorted(maps.Keys(v.def.Variants)) {
		file := "variants/" + name + yamlExt
		variant := v.def.Variants[name]
		v.trust(file, variant.Trust)
		v.holders(file, "items", variant.Holders)
		v.positions(file, "positions", variant.Positions)
	}
}

func (v *validator) trust(file string, entries []TrustEntry) {
	for _, t := range entries {
		field := fmt.Sprintf("trust[%s -> %s]", t.From, t.To)
		for _, who := range []EntityID{t.From, t.To} {
			if !v.isEntity(who) {
				v.add(file, field, string(who), msgUnknownEntity)
			}
		}
		if t.Value < minTrust || t.Value > maxTrust {
			v.add(file, field, strconv.Itoa(t.Value), msgTrustRange)
		}
	}
}

func (v *validator) holders(file, section string, holders map[ItemID]Holder) {
	for _, id := range slices.Sorted(maps.Keys(holders)) {
		h, field := holders[id], fmt.Sprintf("%s[%s]", section, id)
		switch {
		case !v.isItem(id):
			v.add(file, field, string(id), msgUnknownItem)
		case h.Place != "" && !v.isPlace(h.Place):
			v.add(file, field+".at", string(h.Place), msgUnknownPlace)
		case h.Entity != "" && !v.isEntity(h.Entity):
			v.add(file, field+".held_by", string(h.Entity), msgUnknownEntity)
		}
	}
}

func (v *validator) positions(file, section string, positions map[EntityID]PlaceID) {
	for _, who := range slices.Sorted(maps.Keys(positions)) {
		field := section + "." + string(who)
		if !v.isEntity(who) {
			v.add(file, field, string(who), msgUnknownEntity)
		}
		if !v.isPlace(positions[who]) {
			v.add(file, field, string(positions[who]), msgUnknownPlace)
		}
	}
}

func (v *validator) isPlace(id PlaceID) bool { _, ok := v.def.Places[id]; return ok }
func (v *validator) isItem(id ItemID) bool   { _, ok := v.def.Items[id]; return ok }

func (v *validator) isCharacter(id EntityID) bool {
	_, ok := v.def.Characters[id]
	return ok
}

func (v *validator) isEntity(id EntityID) bool { return id == Player || v.isCharacter(id) }

func isVariable(name string) bool {
	return name == varSelf || name == varActor || name == varRecipient || name == varPlayer
}
