package mind

import (
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"lorekeep/internal/memory"
	"lorekeep/internal/world"
)

// Events that only mind produces. They are observed but never reach the
// engine or world_event: the player's line is already in the turn row, and a
// rejected proposal changed nothing.
const (
	evSaid     world.EventType = "said"
	evRejected world.EventType = "proposal_rejected"

	payloadText   = "text"
	payloadAction = "action"
	payloadReason = "reason"
)

// Engine event types and payload keys, as internal/world names them.
const (
	evDeparted      world.EventType = "departed"
	evArrived       world.EventType = "arrived"
	evFarewell      world.EventType = "farewell"
	evItemGiven     world.EventType = "item_given"
	evItemTaken     world.EventType = "item_taken"
	evTrustAdjusted world.EventType = "trust_adjusted"
	evFactShared    world.EventType = "fact_shared"
	evCommitted     world.EventType = "committed"

	payloadTo    = "to"
	payloadFrom  = "from"
	payloadItem  = "item"
	payloadDelta = "delta"
	payloadTrust = "trust"
	payloadLore  = "lore"
	payloadPlace = "place"
	payloadBlock = "block"
)

const (
	// minTrustStep is the smallest trust step architecture §8 gives an
	// importance; a smaller one leaves no memory.
	minTrustStep    = 5
	minutesPerBlock = 6 * minutesPerHour
	// wordSep joins the words of a normalised alias or text.
	wordSep = " "
)

// Aliases maps each way the player can name a world entity, normalised by
// normalise, to the entity's identifier.
type Aliases map[string]string

// NewAliases names every place, item and character of def by its name, and a
// character also by its first name. The world files have no alias lists, so
// names are the only aliases (Q-23). Entities are added in identifier order,
// so when two share an alias the result is always the same.
func NewAliases(def *world.Definition) Aliases {
	a := Aliases{}
	add := func(name, id string) {
		if n := normalise(name); n != "" {
			a[n] = id
		}
	}
	for _, id := range slices.Sorted(maps.Keys(def.Places)) {
		add(def.Places[id].Name, string(id))
	}
	for _, id := range slices.Sorted(maps.Keys(def.Items)) {
		add(def.Items[id].Name, string(id))
	}
	for _, id := range slices.Sorted(maps.Keys(def.Characters)) {
		name := def.Characters[id].Name
		first, _, _ := strings.Cut(name, " ")
		add(name, string(id))
		add(first, string(id))
	}
	return a
}

// Mentioned returns, sorted and without repeats, the entities whose alias
// appears in text as whole words, ignoring case and punctuation.
func (a Aliases) Mentioned(text string) []string {
	padded := wordSep + normalise(text) + wordSep
	var ids []string
	for alias, id := range a {
		if strings.Contains(padded, wordSep+alias+wordSep) && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// normalise lowers text and keeps its words, single-spaced.
func normalise(text string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}), wordSep)
}

// Observe appends to each perceiver's memory stream an observation of every
// event, with the importance of architecture §8. s must be the state right
// after the events (Q-20), so a caller observes the steps of a turn one at a
// time. Only characters keep a stream; events outside the importance table
// (block_started, wait_requested, a trust step under 5) leave none.
func Observe(tx *sql.Tx, s world.State, events []world.Event, aliases Aliases) error {
	for _, e := range events {
		perceive, known := perceptions[e.Type]
		if !known {
			continue
		}
		mentions := len(aliases.Mentioned(e.Payload[payloadText])) > 0
		for _, owner := range observers(s, e) {
			kind, text, ok := perceive(namer{def: s.World, owner: owner}, e)
			if !ok {
				continue
			}
			_, err := memory.Append(tx, memory.Memory{
				Owner: string(owner), Kind: memory.KindObservation, Text: upperFirst(text),
				Importance:    memory.ImportanceFor(kind, mentions),
				CreatedMinute: e.Minute, LastAccessMinute: e.Minute,
			})
			if err != nil {
				return fmt.Errorf("observe %s: %w", e.Type, err)
			}
		}
	}
	return nil
}

// observers are the characters that perceive e. A change of trust and a
// refused proposal happen in the actor's head, so only the actor has them.
func observers(s world.State, e world.Event) []world.EntityID {
	who := world.Perceivers(s, e)
	if e.Type == evTrustAdjusted || e.Type == evRejected {
		who = []world.EntityID{e.Actor}
	}
	return slices.DeleteFunc(who, func(id world.EntityID) bool {
		_, ok := s.World.Characters[id]
		return !ok
	})
}

// perception words e as its owner remembers it, in English like the
// prompts; false leaves no memory.
type perception func(n namer, e world.Event) (memory.ObservationKind, string, bool)

var perceptions = map[world.EventType]perception{
	evSaid: func(n namer, e world.Event) (memory.ObservationKind, string, bool) {
		to := world.EntityID(e.Payload[payloadTo])
		kind := memory.ObsOverheard
		if to == n.owner {
			kind = memory.ObsAddressed
		}
		return seen(kind, `%s said to %s: "%s"`, n.who(e.Actor), n.who(to), quoteMemory(e.Payload[payloadText]))
	},
	evRejected: func(_ namer, e world.Event) (memory.ObservationKind, string, bool) {
		return seen(memory.ObsOwnRejected, "You proposed %s, but it did not happen (%s).", e.Payload[payloadAction], e.Payload[payloadReason])
	},
	evDeparted: func(n namer, e world.Event) (memory.ObservationKind, string, bool) {
		return seen(memory.ObsMovement, "%s left %s for %s.", n.who(e.Actor), n.place(e.Place), n.place(world.PlaceID(e.Payload[payloadTo])))
	},
	evArrived: func(n namer, e world.Event) (memory.ObservationKind, string, bool) {
		return seen(memory.ObsMovement, "%s arrived at %s from %s.", n.who(e.Actor), n.place(e.Place), n.place(world.PlaceID(e.Payload[payloadFrom])))
	},
	evFarewell: func(n namer, e world.Event) (memory.ObservationKind, string, bool) {
		return seen(memory.ObsMovement, "%s ended the conversation.", n.who(e.Actor))
	},
	evItemGiven: func(n namer, e world.Event) (memory.ObservationKind, string, bool) {
		return seen(memory.ObsItem, "%s gave %s to %s.", n.who(e.Actor), n.item(e.Payload[payloadItem]), n.who(world.EntityID(e.Payload[payloadTo])))
	},
	evItemTaken: func(n namer, e world.Event) (memory.ObservationKind, string, bool) {
		return seen(memory.ObsItem, "%s took %s.", n.who(e.Actor), n.item(e.Payload[payloadItem]))
	},
	evTrustAdjusted: perceiveTrust,
	evFactShared:    perceiveFact,
	evCommitted: func(n namer, e world.Event) (memory.ObservationKind, string, bool) {
		block, _ := strconv.Atoi(e.Payload[payloadBlock])
		return seen(memory.ObsCommitment, "%s promised to be at %s from %s.", n.who(e.Actor),
			n.place(world.PlaceID(e.Payload[payloadPlace])), clock(block*minutesPerBlock))
	},
}

func seen(kind memory.ObservationKind, format string, args ...any) (memory.ObservationKind, string, bool) {
	return kind, fmt.Sprintf(format, args...), true
}

// perceiveFact names the entry only to the two who talked about it; a
// bystander does not learn what it was (ADR-0004).
func perceiveFact(n namer, e world.Event) (memory.ObservationKind, string, bool) {
	to := world.EntityID(e.Payload[payloadTo])
	if n.owner != e.Actor && n.owner != to {
		return seen(memory.ObsFactShared, "%s shared something they know with %s.", n.who(e.Actor), n.who(to))
	}
	return seen(memory.ObsFactShared, "%s told %s about %s.", n.who(e.Actor), n.who(to), e.Payload[payloadLore])
}

func perceiveTrust(n namer, e world.Event) (memory.ObservationKind, string, bool) {
	p := e.Payload
	delta, _ := strconv.Atoi(p[payloadDelta])
	verb := "rose"
	if delta < 0 {
		verb, delta = "fell", -delta
	}
	if delta < minTrustStep {
		return "", "", false
	}
	return seen(memory.ObsTrustAdjusted, "Your trust in %s %s by %d to %s.",
		n.who(world.EntityID(p[payloadTo])), verb, delta, p[payloadTrust])
}

// upperFirst starts a sentence whose subject may be "you" or "the traveller".
func upperFirst(text string) string {
	r := []rune(text)
	if len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}

// namer words entities from the owner's point of view.
type namer struct {
	def   *world.Definition
	owner world.EntityID
}

func (n namer) who(id world.EntityID) string {
	switch id {
	case n.owner:
		return "you"
	case world.Player:
		return travellerName
	}
	if c, ok := n.def.Characters[id]; ok {
		return c.Name
	}
	return string(id)
}

func (n namer) place(id world.PlaceID) string {
	if p, ok := n.def.Places[id]; ok {
		return p.Name
	}
	return string(id)
}

func (n namer) item(id string) string {
	if it, ok := n.def.Items[world.ItemID(id)]; ok {
		return it.Name
	}
	return id
}

// quoteMemory is player text as a memory keeps it (AD-6): cleaned like a
// prompt quote, with every double quote and quotation mark, typographic and
// full-width ones included, turned into an apostrophe so it cannot close the
// quotation it sits in.
func quoteMemory(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '"' || r == '\uff02' || unicode.In(r, unicode.Pi, unicode.Pf) {
			return '\''
		}
		return r
	}, cleanPlayerText(text))
}

// rejectedEvent is the memory-only event of a proposal the engine refused.
// Its words come from describe, so no model text reaches the memory (TH-6).
func rejectedEvent(s world.State, actor world.EntityID, r RejectedProposal) world.Event {
	return world.Event{Type: evRejected, Actor: actor, Place: s.Positions[actor], Minute: s.Minute,
		Payload: map[string]string{payloadAction: r.Action.describe(s.World, r.Code != rejUnknownAction), payloadReason: r.reason()}}
}

// saidEvent is the memory-only event of the player's line to a character.
func saidEvent(s world.State, to world.EntityID, text string) world.Event {
	return world.Event{Type: evSaid, Actor: world.Player, Place: s.Positions[world.Player], Minute: s.Minute,
		Payload: map[string]string{payloadTo: string(to), payloadText: text}}
}
