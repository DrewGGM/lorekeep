// Package lore is the world's knowledge: the entries of worlddata/lore,
// who knows each one, and the canaries that reveal a leak (ADR-0004).
package lore

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"

	"go.yaml.in/yaml/v3"
)

const (
	loreFiles      = "lore/*.yaml"
	characterFiles = "characters/*.yaml"
	// residents in known_by stands for every character of the world (world
	// bible §6).
	residents = "residents"
)

// Entry is one piece of lore. A secret carries a Canary, an invented string
// found only in its own text, and a StubTopic, what a character who may
// not tell it says it will not talk about. Reveal is the condition under
// which a knower may share it, in the rules grammar; empty means always.
type Entry struct {
	ID        string
	Text      string
	Tags      []string
	Secret    bool
	Canary    string
	KnownBy   []string
	Reveal    string
	StubTopic string
	// file is where the entry was read, for problems.
	file string
}

type entryFile struct {
	Entries []struct {
		ID        string   `yaml:"id"`
		Text      string   `yaml:"text"`
		Tags      []string `yaml:"tags"`
		Secret    bool     `yaml:"secret"`
		Canary    string   `yaml:"canary"`
		KnownBy   knownBy  `yaml:"known_by"`
		Reveal    string   `yaml:"reveal"`
		StubTopic string   `yaml:"stub_topic"`
	} `yaml:"entries"`
}

// knownBy is a list of characters, or the word residents on its own.
type knownBy struct {
	ids       []string
	residents bool
}

func (k *knownBy) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode && n.Value == residents {
		k.residents = true
		return nil
	}
	if err := n.Decode(&k.ids); err != nil {
		return fmt.Errorf("known_by: a list of characters or %q: %w", residents, err)
	}
	return nil
}

// LoadEntries reads every lore/*.yaml of fsys, which holds the contents of
// worlddata/, in file order. known_by: residents becomes the identifiers
// of the cards in characters/.
func LoadEntries(fsys fs.FS) ([]Entry, error) {
	everyone, err := characterIDs(fsys)
	if err != nil {
		return nil, err
	}
	// Glob fails only on a malformed pattern, and these are constants.
	names, _ := fs.Glob(fsys, loreFiles)
	var out []Entry
	for _, name := range names {
		var f entryFile
		if err := decode(fsys, name, &f, true); err != nil {
			return nil, err
		}
		for _, e := range f.Entries {
			who := e.KnownBy.ids
			if e.KnownBy.residents {
				who = slices.Clone(everyone)
			}
			out = append(out, Entry{
				ID: e.ID, Text: e.Text, Tags: e.Tags, Secret: e.Secret, Canary: e.Canary,
				KnownBy: who, Reveal: e.Reveal, StubTopic: e.StubTopic, file: name,
			})
		}
	}
	return out, nil
}

// characterIDs reads only the id of each card; the world loader checks the
// rest.
func characterIDs(fsys fs.FS) ([]string, error) {
	names, _ := fs.Glob(fsys, characterFiles)
	ids := make([]string, 0, len(names))
	for _, name := range names {
		var card struct {
			ID string `yaml:"id"`
		}
		if err := decode(fsys, name, &card, false); err != nil {
			return nil, err
		}
		ids = append(ids, card.ID)
	}
	return ids, nil
}

// decode reads one YAML file into v; strict refuses fields v does not have.
// A file with only comments holds nothing yet.
func decode(fsys fs.FS, name string, v any, strict bool) error {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(strict)
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
