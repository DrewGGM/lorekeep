package world

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io/fs"
	"maps"
	"slices"

	"go.yaml.in/yaml/v3"
)

const (
	placesFile     = "places.yaml"
	startFile      = "start.yaml"
	characterFiles = "characters/*.yaml"
)

// Load reads the world definition from fsys, which holds the contents of
// worlddata/. It reads nothing else, so tests can pass an in-memory tree.
// ContentHash covers every file read, in reading order.
func Load(fsys fs.FS) (*Definition, error) {
	l := loader{fsys: fsys, hash: sha256.New()}
	var places struct{ Places []Place }
	if err := l.decode(placesFile, &places); err != nil {
		return nil, err
	}
	def := &Definition{
		Places:     map[PlaceID]Place{},
		Characters: map[EntityID]Character{},
		Items:      map[ItemID]Item{},
		Lore:       map[LoreID]bool{},
	}
	for _, p := range places.Places {
		def.Places[p.ID] = p
	}
	// Glob fails only on a malformed pattern, and this one is a constant.
	// Its result is sorted, which keeps the hash order stable.
	names, _ := fs.Glob(fsys, characterFiles)
	for _, name := range names {
		var c Character
		if err := l.decode(name, &c); err != nil {
			return nil, err
		}
		def.Characters[c.ID] = c
	}
	if err := l.decode(startFile, &def.Start); err != nil {
		return nil, err
	}
	if err := checkPlaceRefs(def, places.Places); err != nil {
		return nil, err
	}
	def.ContentHash = hex.EncodeToString(l.hash.Sum(nil))
	return def, nil
}

// NewState returns the state a new session starts from.
func NewState(def *Definition) State {
	s := State{
		World:     def,
		Minute:    def.Start.Minute,
		Positions: maps.Clone(def.Start.Positions),
		Holders:   map[ItemID]Holder{},
		Flags:     map[string]string{},
		Trust:     map[Edge]int{},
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
	return s
}

type loader struct {
	fsys fs.FS
	hash hash.Hash
}

// decode reads one YAML file into v, refusing fields v does not have so a
// typo in the world data fails loudly instead of being ignored.
func (l loader) decode(name string, v any) error {
	data, err := fs.ReadFile(l.fsys, name)
	if err != nil {
		return err
	}
	// Name and length go into the hash too, so moving bytes from one file to
	// the next still changes it.
	l.hash.Write(fmt.Appendf(nil, "%s %d\n", name, len(data)))
	l.hash.Write(data)
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func checkPlaceRefs(def *Definition, places []Place) error {
	for i, p := range places {
		for _, adj := range p.Adjacent {
			if _, ok := def.Places[adj]; !ok {
				return fmt.Errorf("%s: places[%d].adjacent: unknown place %q", placesFile, i, adj)
			}
		}
	}
	for _, who := range slices.Sorted(maps.Keys(def.Start.Positions)) {
		p := def.Start.Positions[who]
		if _, ok := def.Places[p]; !ok {
			return fmt.Errorf("%s: positions.%s: unknown place %q", startFile, who, p)
		}
	}
	return nil
}
