package world

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"maps"
	"path"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	placesFile     = "places.yaml"
	startFile      = "start.yaml"
	itemsFile      = "items.yaml"
	relationsFile  = "relations.yaml"
	schedulesFile  = "schedules.yaml"
	rulesFile      = "rules.yaml"
	characterFiles = "characters/*.yaml"
	variantFiles   = "variants/*.yaml"
	loreFiles      = "lore/*.yaml"
	yamlExt        = ".yaml"

	// scheduleDays is how many days of schedule a new session plans: the
	// story ends at the great low water of the dawn of day 4 (world bible
	// §10).
	scheduleDays    = 4
	sourceSchedule  = "schedule"
	bondKin         = "kin"
	bondRole        = "role"
	msgOneHolder    = "needs exactly one of at and held_by"
	msgFileMissing  = "file missing; the world has none of what it holds"
	msgBadPredicate = "predicate does not parse: "
	msgTwice        = "defined twice"
)

// Bond is a static tie from relations.yaml: kin between two characters, or
// the role a character has at a place. Label is how From would call it.
type Bond struct {
	Kind  string
	From  EntityID
	To    string
	Label string
}

// TrustEntry is one directed trust value.
type TrustEntry struct {
	From  EntityID `yaml:"from"`
	To    EntityID `yaml:"to"`
	Value int      `yaml:"value"`
}

// Variant overrides parts of the start state for an evaluation scenario
// (world bible §10). Every field is optional.
type Variant struct {
	Trust     []TrustEntry
	Holders   map[ItemID]Holder
	Flags     []string
	Positions map[EntityID]PlaceID
}

// placement is where an item is, as items.yaml and variants spell it:
// exactly one of at (a place) and held_by (a character or the player).
type placement struct {
	At     PlaceID  `yaml:"at"`
	HeldBy EntityID `yaml:"held_by"`
}

type itemEntry struct {
	Item      `yaml:",inline"`
	placement `yaml:",inline"`
}

type bondEntry struct {
	From  EntityID `yaml:"from"`
	To    string   `yaml:"to"`
	Label string   `yaml:"label"`
}

type triggerEntry struct {
	Event   EventType  `yaml:"event"`
	Item    ItemID     `yaml:"item"`
	Actor   EntityID   `yaml:"actor"`
	To      []EntityID `yaml:"to"`
	Lore    LoreID     `yaml:"lore"`
	SetFlag string     `yaml:"set_flag"`
}

type variantEntry struct {
	Trust     []TrustEntry         `yaml:"trust"`
	Items     map[ItemID]placement `yaml:"items"`
	Flags     []string             `yaml:"flags"`
	Positions map[EntityID]PlaceID `yaml:"positions"`
}

// Load reads the world definition from fsys, which holds the contents of
// worlddata/. It reads nothing else, so tests can pass an in-memory tree.
// It fails only on a required file that is missing or a file that is not
// the YAML it should be; Validate finds everything else, including what
// Load could not build, such as a predicate that does not parse.
// ContentHash covers every file read, in reading order, and the lore files,
// which package lore reads: a change to the lore must change the hash too,
// or a world index built from old lore would pass for current.
func Load(fsys fs.FS) (*Definition, error) {
	l := &loader{fsys: fsys, hash: sha256.New()}
	def := &Definition{
		Places:     map[PlaceID]Place{},
		Characters: map[EntityID]Character{},
		Items:      map[ItemID]Item{},
		Lore:       map[LoreID]bool{},
		Rules:      Rules{Give: map[ItemID]Predicate{}, Access: map[PlaceID]Predicate{}},
		Schedules:  map[EntityID][]PlaceID{},
		Variants:   map[string]Variant{},
	}
	steps := []func(*Definition) error{
		l.places, l.characters, l.start, l.items, l.relations, l.schedules, l.rules, l.variants,
	}
	for _, step := range steps {
		if err := step(def); err != nil {
			return nil, err
		}
	}
	if err := l.hashLore(); err != nil {
		return nil, err
	}
	def.loadProblems = l.problems
	def.ContentHash = hex.EncodeToString(l.hash.Sum(nil))
	return def, nil
}

// NewState returns the state a new session starts from: the start
// positions, item holders and trust, the knowers of each lore entry, and
// each character's schedule as plan blocks for the first scheduleDays days.
func NewState(def *Definition) State {
	s := State{
		World:     def,
		Minute:    def.Start.Minute,
		Positions: cloneMap(def.Start.Positions),
		Holders:   cloneMap(def.Start.Holders),
		Flags:     map[string]string{},
		Trust:     cloneMap(def.Start.Trust),
		Knows:     map[EntityID]map[LoreID]bool{},
		Plans:     map[EntityID][]PlanBlock{},
	}
	for id, knowers := range def.KnownBy {
		for _, who := range knowers {
			if s.Knows[who] == nil {
				s.Knows[who] = map[LoreID]bool{}
			}
			s.Knows[who][id] = true
		}
	}
	for who, places := range def.Schedules {
		for day := 1; day <= scheduleDays; day++ {
			for block, place := range places {
				start := block * minutesPerBlock
				s.Plans[who] = append(s.Plans[who], PlanBlock{Day: day, StartMinute: start,
					EndMinute: start + minutesPerBlock, Place: place, Source: sourceSchedule})
			}
		}
	}
	return s
}

// ApplyVariant returns the start state with the overrides of the variant
// called name.
func ApplyVariant(def *Definition, name string) (State, error) {
	v, ok := def.Variants[name]
	if !ok {
		return State{}, fmt.Errorf("world: no variant %q", name)
	}
	s := NewState(def)
	for _, t := range v.Trust {
		s.Trust[Edge{Src: t.From, Dst: t.To}] = t.Value
	}
	maps.Copy(s.Holders, v.Holders)
	for _, f := range v.Flags {
		s.Flags[f] = flagSet
	}
	maps.Copy(s.Positions, v.Positions)
	return s, nil
}

// cloneMap is maps.Clone that returns an empty map for nil, so every map of
// a new state is writable.
func cloneMap[M ~map[K]V, K comparable, V any](m M) M {
	out := make(M, len(m))
	maps.Copy(out, m)
	return out
}

type loader struct {
	fsys     fs.FS
	hash     hash.Hash
	problems []Problem
}

func (l *loader) places(def *Definition) error {
	var places struct{ Places []Place }
	if err := l.decode(placesFile, &places); err != nil {
		return err
	}
	for _, p := range places.Places {
		if _, dup := def.Places[p.ID]; dup {
			l.problem(placesFile, "places", string(p.ID), msgTwice)
		}
		def.Places[p.ID] = p
	}
	return nil
}

func (l *loader) characters(def *Definition) error {
	// Glob fails only on a malformed pattern, and this one is a constant.
	// Its result is sorted, which keeps the hash order stable.
	names, _ := fs.Glob(l.fsys, characterFiles)
	for _, name := range names {
		var c Character
		if err := l.decode(name, &c); err != nil {
			return err
		}
		if _, dup := def.Characters[c.ID]; dup {
			l.problem(name, "id", string(c.ID), msgTwice)
		}
		def.Characters[c.ID] = c
	}
	return nil
}

func (l *loader) start(def *Definition) error {
	return l.decode(startFile, &def.Start)
}

func (l *loader) items(def *Definition) error {
	var file struct{ Items []itemEntry }
	if ok, err := l.optional(itemsFile, &file); !ok {
		return err
	}
	def.Start.Holders = map[ItemID]Holder{}
	for _, e := range file.Items {
		if _, dup := def.Items[e.ID]; dup {
			l.problem(itemsFile, "items", string(e.ID), msgTwice)
		}
		def.Items[e.ID] = e.Item
		if h, ok := e.holder(); ok {
			def.Start.Holders[e.ID] = h
		} else {
			l.problem(itemsFile, fmt.Sprintf("items[%s]", e.ID), e.String(), msgOneHolder)
		}
	}
	return nil
}

func (l *loader) relations(def *Definition) error {
	var file struct {
		Trust []TrustEntry
		Kin   []bondEntry
		Roles []bondEntry
	}
	if ok, err := l.optional(relationsFile, &file); !ok {
		return err
	}
	def.Start.Trust = map[Edge]int{}
	for _, t := range file.Trust {
		edge := Edge{Src: t.From, Dst: t.To}
		if _, dup := def.Start.Trust[edge]; dup {
			l.problem(relationsFile, fmt.Sprintf("trust[%s -> %s]", t.From, t.To), "", msgTwice)
		}
		def.Start.Trust[edge] = t.Value
	}
	for _, b := range file.Kin {
		def.Bonds = append(def.Bonds, Bond{Kind: bondKin, From: b.From, To: b.To, Label: b.Label})
	}
	for _, b := range file.Roles {
		def.Bonds = append(def.Bonds, Bond{Kind: bondRole, From: b.From, To: b.To, Label: b.Label})
	}
	return nil
}

func (l *loader) schedules(def *Definition) error {
	_, err := l.optional(schedulesFile, &def.Schedules)
	return err
}

func (l *loader) rules(def *Definition) error {
	var file struct {
		Give     map[ItemID]string
		Access   map[PlaceID]string
		Triggers []triggerEntry
	}
	if ok, err := l.optional(rulesFile, &file); !ok {
		return err
	}
	for id, src := range file.Give {
		if p, ok := l.predicate(rulesFile, "give."+string(id), src); ok {
			def.Rules.Give[id] = p
		}
	}
	for id, src := range file.Access {
		if p, ok := l.predicate(rulesFile, "access."+string(id), src); ok {
			def.Rules.Access[id] = p
		}
	}
	for _, t := range file.Triggers {
		def.Rules.Triggers = append(def.Rules.Triggers, Trigger(t))
	}
	return nil
}

func (l *loader) variants(def *Definition) error {
	// As for characters: a constant pattern, a sorted result.
	names, _ := fs.Glob(l.fsys, variantFiles)
	for _, name := range names {
		var e variantEntry
		if err := l.decode(name, &e); err != nil {
			return err
		}
		v := Variant{Trust: e.Trust, Flags: e.Flags, Positions: e.Positions, Holders: map[ItemID]Holder{}}
		for id, p := range e.Items {
			if h, ok := p.holder(); ok {
				v.Holders[id] = h
			} else {
				l.problem(name, "items."+string(id), p.String(), msgOneHolder)
			}
		}
		def.Variants[strings.TrimSuffix(path.Base(name), yamlExt)] = v
	}
	return nil
}

func (l *loader) hashLore() error {
	// As for characters: a constant pattern, a sorted result.
	names, _ := fs.Glob(l.fsys, loreFiles)
	for _, name := range names {
		data, err := fs.ReadFile(l.fsys, name)
		if err != nil {
			return err
		}
		l.hashFile(name, data)
	}
	return nil
}

// predicate parses src, recording a problem if it does not parse.
func (l *loader) predicate(file, field, src string) (Predicate, bool) {
	p, err := ParsePredicate(src)
	if err != nil {
		l.problem(file, field, src, msgBadPredicate+err.Error())
		return Predicate{}, false
	}
	return p, true
}

func (l *loader) problem(file, field, value, msg string) {
	l.problems = append(l.problems, Problem{File: file, Field: field, Value: value, Message: msg})
}

// optional decodes name into v and reports whether it was there. A missing
// file is a warning, since content arrives one file at a time (TD-11).
func (l *loader) optional(name string, v any) (bool, error) {
	err := l.decode(name, v)
	if errors.Is(err, fs.ErrNotExist) {
		l.problems = append(l.problems, Problem{File: name, Message: msgFileMissing, Warning: true})
		return false, nil
	}
	return err == nil, err
}

// decode reads one YAML file into v, refusing fields v does not have so a
// typo in the world data fails loudly instead of being ignored.
func (l *loader) decode(name string, v any) error {
	data, err := fs.ReadFile(l.fsys, name)
	if err != nil {
		return err
	}
	l.hashFile(name, data)
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	// A file with only comments decodes to io.EOF: it holds nothing yet.
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// hashFile adds one file to the content hash. Name and length go in too, so
// moving bytes from one file to the next still changes it.
func (l *loader) hashFile(name string, data []byte) {
	l.hash.Write(fmt.Appendf(nil, "%s %d\n", name, len(data)))
	l.hash.Write(data)
}

func (p placement) String() string {
	return fmt.Sprintf("at=%s held_by=%s", p.At, p.HeldBy)
}

func (p placement) holder() (Holder, bool) {
	if (p.At == "") == (p.HeldBy == "") {
		return Holder{}, false
	}
	return Holder{Place: p.At, Entity: p.HeldBy}, true
}
