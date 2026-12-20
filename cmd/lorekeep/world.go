package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"

	"lorekeep/internal/lore"
	"lorekeep/internal/world"
)

const (
	worldUsage = "usage: lorekeep world validate <dir> [--strict]"
	strictFlag = "--strict"
	// characterFiles and variantFiles are the world files besides the lore
	// that a canary must stay out of: persona cards, with their initial
	// memories, and variants.
	characterFiles = "characters/*.yaml"
	variantFiles   = "variants/*.yaml"
	loreProblem    = "lore"
)

// worldCmd runs `world validate`: it prints every problem of the world and
// the lore in dir and fails if any is an error, or any at all with --strict
// (TD-11).
func worldCmd(args []string, out io.Writer) error {
	dir, strict, err := validateArgs(args)
	if err != nil {
		return err
	}
	_, problems, err := checkWorld(dir)
	if err != nil {
		return err
	}
	failing := 0
	for _, p := range problems {
		if _, err := fmt.Fprintln(out, p); err != nil {
			return err
		}
		if !p.Warning || strict {
			failing++
		}
	}
	if failing > 0 {
		return fmt.Errorf("world validate: %d of %d problems fail the check", failing, len(problems))
	}
	_, err = fmt.Fprintf(out, "world validate: %s is valid, %d warnings\n", dir, len(problems))
	return err
}

// validateArgs reads `validate <dir> [--strict]`, with the flag before or
// after the directory.
func validateArgs(args []string) (dir string, strict bool, err error) {
	if len(args) == 0 || args[0] != "validate" {
		return "", false, errors.New(worldUsage)
	}
	for _, a := range args[1:] {
		switch {
		case a == strictFlag:
			strict = true
		case dir == "" && a != "" && a[0] != '-':
			dir = a
		default:
			return "", false, errors.New(worldUsage)
		}
	}
	if dir == "" {
		return "", false, errors.New(worldUsage)
	}
	return dir, strict, nil
}

// loadWorld loads the world in dir with its lore attached and refuses one
// with an error-level problem, so the server never runs a world that
// `world validate` rejects.
func loadWorld(dir string) (*world.Definition, error) {
	def, problems, err := checkWorld(dir)
	if err != nil {
		return nil, err
	}
	for _, p := range problems {
		if !p.Warning {
			return nil, fmt.Errorf("world %s: %s (run lorekeep world validate %s)", dir, p, dir)
		}
	}
	return def, nil
}

// checkWorld loads the world and the lore in dir, attaches the lore and
// returns the problems of both. Lore goes first because a trigger may name
// an entry (Q-24).
func checkWorld(dir string) (*world.Definition, []world.Problem, error) {
	fsys := os.DirFS(dir)
	def, err := world.Load(fsys)
	if err != nil {
		return nil, nil, err
	}
	entries, err := lore.LoadEntries(fsys)
	if err != nil {
		return nil, nil, err
	}
	files, err := canaryTexts(fsys)
	if err != nil {
		return nil, nil, err
	}
	characters := make([]string, 0, len(def.Characters))
	for _, id := range slices.Sorted(maps.Keys(def.Characters)) {
		characters = append(characters, string(id))
	}
	problems := lore.Validate(entries, lore.TextSources{Characters: characters, Files: files})
	// lore.Validate has reported every reason AttachLore could fail, so
	// what it is given leaves those out and the world's own checks see the
	// lore that is sound.
	if err := world.AttachLore(def, loreRefs(def, entries)); err != nil {
		problems = append(problems, world.Problem{File: loreProblem, Message: strings.ReplaceAll(err.Error(), "\n", "; ")})
	}
	return def, append(problems, world.Validate(def)...), nil
}

// canaryTexts reads the persona cards and variants by file name.
func canaryTexts(fsys fs.FS) (map[string]string, error) {
	files := map[string]string{}
	for _, pattern := range []string{characterFiles, variantFiles} {
		// Glob fails only on a malformed pattern, and these are constants.
		names, _ := fs.Glob(fsys, pattern)
		for _, name := range names {
			data, err := fs.ReadFile(fsys, name)
			if err != nil {
				return nil, err
			}
			files[name] = string(data)
		}
	}
	return files, nil
}

// loreRefs is entries as the engine takes them, without a second entry of
// the same identifier, an unknown knower or a reveal condition that does not
// parse.
func loreRefs(def *world.Definition, entries []lore.Entry) []world.LoreRef {
	var refs []world.LoreRef
	seen := map[string]bool{}
	for _, e := range entries {
		if seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		var knownBy []world.EntityID
		for _, who := range e.KnownBy {
			if _, ok := def.Characters[world.EntityID(who)]; ok {
				knownBy = append(knownBy, world.EntityID(who))
			}
		}
		reveal := e.Reveal
		if _, err := world.ParsePredicate(reveal); err != nil {
			reveal = ""
		}
		refs = append(refs, world.LoreRef{ID: world.LoreID(e.ID), KnownBy: knownBy, Reveal: reveal})
	}
	return refs
}
