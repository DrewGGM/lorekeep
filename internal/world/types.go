// Package world is the rules engine: the world state, the action catalog and
// the only function that changes the state, Apply. It is pure: it reads no
// clock, randomness, database or network, so the same input always gives the
// same output.
package world

// EntityID identifies a character or the player.
type EntityID string

// PlaceID identifies a place.
type PlaceID string

// ItemID identifies an item.
type ItemID string

// LoreID identifies a lore entry.
type LoreID string

// Player is the entity the human plays; it is not a Definition character.
const Player EntityID = "player"

// Definition is the immutable world loaded from worlddata/.
type Definition struct {
	Places     map[PlaceID]Place
	Characters map[EntityID]Character
	Items      map[ItemID]Item
	Lore       map[LoreID]bool
	// Reveal and KnownBy come from AttachLore: the condition under which a
	// knower may share an entry, and who knows it when a session starts.
	Reveal  map[LoreID]Predicate
	KnownBy map[LoreID][]EntityID
	Rules   Rules
	Start   Start
	Bonds   []Bond
	// Schedules holds each character's place for tide blocks 0 to 3.
	Schedules map[EntityID][]PlaceID
	// Variants are the named start states of evaluation scenarios.
	Variants map[string]Variant
	// ContentHash identifies the exact world files a session or a result
	// was produced with.
	ContentHash string
	// loadProblems is what Load read but could not build; Validate
	// reports it.
	loadProblems []Problem
}

// Start is where a new session begins. Holders and Trust come from
// items.yaml and relations.yaml, the rest from start.yaml.
type Start struct {
	Minute    int
	Positions map[EntityID]PlaceID
	Holders   map[ItemID]Holder `yaml:"-"`
	Trust     map[Edge]int      `yaml:"-"`
}

// Place is a location and the places reachable from it in one move.
type Place struct {
	ID       PlaceID
	Name     string
	Adjacent []PlaceID
}

// Character is a non-player character. Persona is the short card, in
// English, that the prompts quote; Memories are the observations it starts
// with, and Fallbacks the in-character lines a turn that runs out of time
// answers with (FR-24).
type Character struct {
	ID        EntityID
	Name      string
	Trade     string
	Persona   string
	Memories  []string
	Fallbacks []string
}

// Item is an object that a place, a character or the player holds.
type Item struct {
	ID       ItemID
	Name     string
	Takeable bool
}

// State is the mutable world of one session. Apply never writes to the maps
// it receives; it copies the ones it changes.
type State struct {
	World     *Definition
	Minute    int
	Positions map[EntityID]PlaceID
	Holders   map[ItemID]Holder
	Flags     map[string]string
	Trust     map[Edge]int
	Knows     map[EntityID]map[LoreID]bool
	Plans     map[EntityID][]PlanBlock
	Turn      TurnScope
}

// Holder says who holds an item: exactly one of Place or Entity is set.
type Holder struct {
	Place  PlaceID
	Entity EntityID
}

// Edge is a directed relation from Src to Dst.
type Edge struct {
	Src, Dst EntityID
}

// PlanBlock is a stretch of a character's day spent at one place.
type PlanBlock struct {
	Day         int
	StartMinute int
	EndMinute   int
	Place       PlaceID
	Activity    string
	Source      string
}

// TurnScope holds what the rules need to know about the turn in progress:
// who takes part and which trust edges were already adjusted, since trust
// moves at most once per recipient and turn.
type TurnScope struct {
	ID            string
	Participants  map[EntityID]bool
	TrustAdjusted map[EntityID]bool
}

// ActionType names an action of the catalog.
type ActionType string

// Action is a proposed change. Actor is set by the server, never by the
// model; the other fields are the arguments the action type takes.
type Action struct {
	Type       ActionType
	Actor      EntityID
	Place      PlaceID
	Item       ItemID
	To, Target EntityID
	Delta      int
	Lore       LoreID
	Block      int
	Blocks     int
}

// EventType names something that happened in the world.
type EventType string

// Event is a fact produced by an applied action.
type Event struct {
	Type    EventType
	Actor   EntityID
	Place   PlaceID
	Minute  int
	Payload map[string]string
}

// RejectionCode classifies why the engine refused an action.
type RejectionCode string

// Rejection is the engine refusing an action. It is a value, not an error:
// a rejected proposal is a normal outcome of a turn.
type Rejection struct {
	Code         RejectionCode
	Precondition string
}

// View is what one entity perceives of the world.
type View struct {
	Minute       int   `json:"minute"`
	Place        Ref   `json:"place"`
	Characters   []Ref `json:"characters"`
	Carried      []Ref `json:"carried"`
	VisibleItems []Ref `json:"visible_items"`
}

// Ref names an entity, place or item for display.
type Ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
