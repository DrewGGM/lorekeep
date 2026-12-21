package world

import (
	"fmt"
	"maps"
	"slices"

	"pgregory.net/rapid"
)

// Generators for the property test of the invariants: small worlds in a
// reachable state, and actions that mix valid and invalid identifiers,
// character and player actors.

const (
	invalidPlace = "nowhere"
	invalidItem  = "sword"
	invalidLore  = "forged"
	invalidActor = "ghost"
)

// flags are the flags the generated triggers set and the rules read.
var flags = []string{"f0", "f1", "f2"}

// eventTypes are the events an applied action can emit, for triggers.
// Keep it in step with the ev* constants of the engine.
var eventTypes = []EventType{evDeparted, evArrived, evFarewell, evItemGiven, evItemTaken, evTrustAdjusted, evFactShared, evCommitted, evWaitRequested, evBlockStarted}

// genState draws a world of 2 to 5 places joined in a line, with up to 4
// extra symmetric edges, 1 to 3 characters, up to 5 items, 3 lore entries
// and 3 triggers, and a state built by NewState with everything placed at
// random and a turn open between the player and one character.
func genState(t *rapid.T) State {
	def := &Definition{Places: map[PlaceID]Place{}, Characters: map[EntityID]Character{}, Items: map[ItemID]Item{}, Lore: map[LoreID]bool{}}
	places := genPlaces(t, def)
	characters := make([]EntityID, rapid.IntRange(1, 3).Draw(t, "characters"))
	for i := range characters {
		characters[i] = EntityID(fmt.Sprintf("c%d", i))
		def.Characters[characters[i]] = Character{ID: characters[i], Name: string(characters[i])}
	}
	entities := append([]EntityID{Player}, characters...)
	def.Start.Minute = rapid.IntRange(0, 3*minutesPerDay).Draw(t, "minute")
	def.Start.Positions = map[EntityID]PlaceID{}
	for _, e := range entities {
		def.Start.Positions[e] = rapid.SampledFrom(places).Draw(t, "position")
	}
	items := genItems(t, def)
	genLore(t, def, characters, items)
	genTriggers(t, def, entities, items)
	s := NewState(def)
	placeItems(t, &s, places, entities)
	genSchedules(t, &s, places, characters)
	for _, src := range entities {
		for _, dst := range entities {
			if src != dst && rapid.Bool().Draw(t, "has trust") {
				s.Trust[Edge{Src: src, Dst: dst}] = rapid.IntRange(minTrust, maxTrust).Draw(t, "trust")
			}
		}
	}
	return genTurn(t, s, 0)
}

// genTurn opens turn n between the player and a character drawn from s.
func genTurn(t *rapid.T, s State, n int) State {
	speaker := rapid.SampledFrom(slices.Sorted(maps.Keys(s.World.Characters))).Draw(t, "speaker")
	return s.BeginTurn(fmt.Sprintf("t%d", n), []EntityID{Player, speaker})
}

func genPlaces(t *rapid.T, def *Definition) []PlaceID {
	places := make([]PlaceID, rapid.IntRange(2, 5).Draw(t, "places"))
	adjacent := map[PlaceID][]PlaceID{}
	link := func(a, b PlaceID) {
		if a != b && !slices.Contains(adjacent[a], b) {
			adjacent[a] = append(adjacent[a], b)
			adjacent[b] = append(adjacent[b], a)
		}
	}
	for i := range places {
		places[i] = PlaceID(fmt.Sprintf("p%d", i))
		if i > 0 {
			link(places[i-1], places[i])
		}
	}
	for range rapid.IntRange(0, 4).Draw(t, "extra edges") {
		link(rapid.SampledFrom(places).Draw(t, "from"), rapid.SampledFrom(places).Draw(t, "to"))
	}
	for _, p := range places {
		def.Places[p] = Place{ID: p, Name: string(p), Adjacent: adjacent[p]}
	}
	return places
}

// genItems adds up to 5 items to def, one in four with a delivery rule.
func genItems(t *rapid.T, def *Definition) []ItemID {
	def.Rules.Give = map[ItemID]Predicate{}
	items := make([]ItemID, rapid.IntRange(0, 5).Draw(t, "items"))
	for i := range items {
		items[i] = ItemID(fmt.Sprintf("i%d", i))
		def.Items[items[i]] = Item{ID: items[i], Name: string(items[i]), Takeable: rapid.Bool().Draw(t, "takeable")}
	}
	for _, id := range items {
		if rapid.IntRange(0, 3).Draw(t, "give rule") == 0 {
			def.Rules.Give[id] = genPredicate(t, items)
		}
	}
	return items
}

func placeItems(t *rapid.T, s *State, places []PlaceID, entities []EntityID) {
	for _, id := range slices.Sorted(maps.Keys(s.World.Items)) {
		if rapid.Bool().Draw(t, "lying") {
			s.Holders[id] = Holder{Place: rapid.SampledFrom(places).Draw(t, "lies at")}
		} else {
			s.Holders[id] = Holder{Entity: rapid.SampledFrom(entities).Draw(t, "held by")}
		}
	}
}

// genSchedules gives each character a scheduled place for some of the
// eight blocks after the current one, so Tick has someone to move.
func genSchedules(t *rapid.T, s *State, places []PlaceID, characters []EntityID) {
	now := currentBlock(*s)
	for _, c := range characters {
		for b := now + 1; b <= now+2*blocksPerDay; b++ {
			if rapid.Bool().Draw(t, "scheduled") {
				start := b % blocksPerDay * minutesPerBlock
				s.Plans[c] = append(s.Plans[c], PlanBlock{Day: b/blocksPerDay + 1, StartMinute: start, EndMinute: start + minutesPerBlock,
					Place: rapid.SampledFrom(places).Draw(t, "scheduled at"), Source: "schedule"})
			}
		}
	}
}

// genPredicate draws a conjunction of 1 or 2 terms of any kind, over the
// variables and the world's items and flags.
func genPredicate(t *rapid.T, items []ItemID) Predicate {
	terms := make([]term, rapid.IntRange(1, 2).Draw(t, "terms"))
	entity := rapid.SampledFrom([]string{varSelf, varActor, varRecipient, varPlayer})
	for i := range terms {
		switch rapid.IntRange(0, 3).Draw(t, "term kind") {
		case 0:
			terms[i] = term{kind: termTrust, a: entity.Draw(t, "trust from"), b: entity.Draw(t, "trust to"),
				op: rapid.SampledFrom(comparisons).Draw(t, "op"), n: rapid.IntRange(-20, 40).Draw(t, "bound")}
		case 1:
			terms[i] = term{kind: termFlag, a: rapid.SampledFrom(flags).Draw(t, "flag")}
		case 2:
			item := invalidItem
			if len(items) > 0 {
				item = string(rapid.SampledFrom(items).Draw(t, "held item"))
			}
			terms[i] = term{kind: termHolds, a: entity.Draw(t, "holder"), b: item}
		default:
			terms[i] = term{kind: termTide, a: rapid.SampledFrom([]string{tideLow, tideHigh}).Draw(t, "tide")}
		}
	}
	return Predicate{terms: terms}
}

func genLore(t *rapid.T, def *Definition, characters []EntityID, items []ItemID) {
	var refs []LoreRef
	for i := range rapid.IntRange(0, 3).Draw(t, "lore") {
		ref := LoreRef{ID: LoreID(fmt.Sprintf("l%d", i))}
		for _, c := range characters {
			if rapid.Bool().Draw(t, "knows") {
				ref.KnownBy = append(ref.KnownBy, c)
			}
		}
		if rapid.Bool().Draw(t, "has reveal") {
			ref.Reveal = genPredicate(t, items).String()
		}
		refs = append(refs, ref)
	}
	if err := AttachLore(def, refs); err != nil {
		t.Fatalf("AttachLore: %v", err)
	}
}

// genTriggers adds up to 3 triggers on any event, each field left empty
// or drawn from the world.
func genTriggers(t *rapid.T, def *Definition, entities []EntityID, items []ItemID) {
	for range rapid.IntRange(0, 3).Draw(t, "triggers") {
		tr := Trigger{Event: rapid.SampledFrom(eventTypes).Draw(t, "trigger event"), SetFlag: rapid.SampledFrom(flags).Draw(t, "sets")}
		if len(items) > 0 && rapid.Bool().Draw(t, "on item") {
			tr.Item = rapid.SampledFrom(items).Draw(t, "trigger item")
		}
		if rapid.Bool().Draw(t, "on actor") {
			tr.Actor = rapid.SampledFrom(entities).Draw(t, "trigger actor")
		}
		if rapid.Bool().Draw(t, "on recipient") {
			tr.To = []EntityID{rapid.SampledFrom(entities).Draw(t, "trigger recipient")}
		}
		if lore := slices.Sorted(maps.Keys(def.Lore)); len(lore) > 0 && rapid.Bool().Draw(t, "on lore") {
			tr.Lore = rapid.SampledFrom(lore).Draw(t, "trigger lore")
		}
		def.Rules.Triggers = append(def.Rules.Triggers, tr)
	}
}

// genAction draws, three times in five, an action the decision schema
// offers its actor; otherwise anyAction.
func genAction(t *rapid.T, s State) Action {
	if rapid.IntRange(0, 4).Draw(t, "from the schema") < 3 {
		return schemaAction(t, s, rapid.SampledFrom(slices.Sorted(maps.Keys(s.Positions))).Draw(t, "schema actor"))
	}
	return anyAction(t, s)
}

// schemaAction draws one of the actions the schema offers actor, with
// arguments from the schema's own values. Every actor is offered one:
// characters can always end a conversation and the player can wait.
func schemaAction(t *rapid.T, s State, actor EntityID) Action {
	var offered []actionSpec
	for _, spec := range catalog {
		if _, ok := spec.branch(s, actor); ok {
			offered = append(offered, spec)
		}
	}
	if len(offered) == 0 {
		t.Fatalf("the schema offers %s nothing", actor)
	}
	spec := offered[rapid.IntRange(0, len(offered)-1).Draw(t, "offered")]
	a := Action{Type: spec.typ, Actor: actor}
	for _, arg := range spec.args {
		if arg.bounds != nil {
			r := rapid.SampledFrom(arg.bounds(s, actor)).Draw(t, arg.name+" range")
			setArg(t, &a, arg.name, "", rapid.IntRange(r.lo, r.hi).Draw(t, arg.name))
			continue
		}
		setArg(t, &a, arg.name, rapid.SampledFrom(arg.options(s, actor)).Draw(t, arg.name), 0)
	}
	return a
}

func setArg(t *rapid.T, a *Action, name, id string, n int) {
	switch name {
	case "place_id":
		a.Place = PlaceID(id)
	case "item_id":
		a.Item = ItemID(id)
	case "to":
		a.To = EntityID(id)
	case "target_id":
		a.Target = EntityID(id)
	case "lore_id":
		a.Lore = LoreID(id)
	case "delta":
		a.Delta = n
	case "block":
		a.Block = n
	case "blocks":
		a.Blocks = n
	default:
		t.Fatalf("the generator does not know the argument %q", name)
	}
}

// anyAction draws an action of any catalog type or an unknown one, by a
// character, the player or an unknown actor, with every argument a valid
// identifier four times in five.
func anyAction(t *rapid.T, s State) Action {
	types := []ActionType{"fly_to"}
	for _, spec := range catalog {
		types = append(types, spec.typ)
	}
	entities := stringKeys(s.Positions)
	a := Action{Type: rapid.SampledFrom(types).Draw(t, "type"), Actor: EntityID(rapid.SampledFrom(entities).Draw(t, "actor"))}
	if rapid.IntRange(0, 9).Draw(t, "unknown actor") == 0 {
		a.Actor = invalidActor
	}
	pick := func(field string, ids []string, invalid string) string {
		if len(ids) == 0 || rapid.IntRange(0, 4).Draw(t, field+" invalid") == 0 {
			return invalid
		}
		return rapid.SampledFrom(ids).Draw(t, field)
	}
	a.Place = PlaceID(pick("place_id", allPlaces(s, a.Actor), invalidPlace))
	a.Item = ItemID(pick("item_id", stringKeys(s.World.Items), invalidItem))
	a.Lore = LoreID(pick("lore_id", stringKeys(s.World.Lore), invalidLore))
	a.To = EntityID(pick("to", entities, invalidActor))
	a.Target = EntityID(pick("target_id", entities, invalidActor))
	a.Delta = rapid.IntRange(-12, 12).Draw(t, "delta")
	now := currentBlock(s)
	a.Block = rapid.IntRange(now-1, now+blocksPerDay+1).Draw(t, "block")
	a.Blocks = rapid.IntRange(0, 3).Draw(t, "blocks")
	return a
}

// stringKeys returns the keys of m as sorted strings.
func stringKeys[K ~string, V any](m map[K]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, string(k))
	}
	slices.Sort(out)
	return out
}
