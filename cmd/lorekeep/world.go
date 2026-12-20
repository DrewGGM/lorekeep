package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"lorekeep/internal/embed"
	"lorekeep/internal/lore"
	"lorekeep/internal/session"
	"lorekeep/internal/world"
)

const (
	worldUsage = "usage: lorekeep world validate <dir> [--strict] | world build <dir> [--provider fake|ollama] [--out <file>]"
	strictFlag = "--strict"
	// characterFiles and variantFiles are the world files besides the lore
	// that a canary must stay out of: persona cards, with their initial
	// memories, and variants.
	characterFiles = "characters/*.yaml"
	variantFiles   = "variants/*.yaml"
	loreProblem    = "lore"
	worldIndexFile = "world.db"
	// buildTimeout bounds the embedding of the whole lore, about a hundred
	// short texts.
	buildTimeout = 10 * time.Minute
	// fakeEmbedDim is the dimension of qwen3-embedding:0.6b, so an index
	// built with the fake has the shape of a real one.
	fakeEmbedDim      = 1024
	defaultEmbedModel = "qwen3-embedding:0.6b"
)

// worldCmd runs `world build` or `world validate`.
func worldCmd(args []string, out io.Writer) error {
	if len(args) > 0 && args[0] == "build" {
		return worldBuild(args[1:], out)
	}
	return worldValidate(args, out)
}

// worldValidate prints every problem of the world and the lore in dir and
// fails if any is an error, or any at all with --strict (TD-11).
func worldValidate(args []string, out io.Writer) error {
	dir, strict, err := validateArgs(args)
	if err != nil {
		return err
	}
	_, _, problems, err := checkWorld(dir)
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

// worldBuild runs `world build <dir> [--provider fake|ollama] [--out <file>]`:
// it embeds the lore of the valid world in dir and writes the world index,
// by default data/world.db. The index is written beside the old one and
// only replaces it once complete, so a failed build keeps the last good one.
func worldBuild(args []string, out io.Writer) error {
	dir, provider, path, err := buildArgs(args)
	if err != nil {
		return err
	}
	e, err := embedder(provider)
	if err != nil {
		return err
	}
	def, entries, err := loadWorld(dir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), buildTimeout)
	defer cancel()
	if err := writeIndex(ctx, path, entries, e, def.ContentHash); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "world build: %d entries embedded with %s (%d dimensions) into %s\n",
		len(entries), e.Model(), e.Dim(), path)
	return err
}

// buildArgs reads `build <dir>` and its flags, before or after the
// directory.
func buildArgs(args []string) (dir, provider, path string, err error) {
	flags := flag.NewFlagSet("world build", flag.ContinueOnError)
	p := flags.String("provider", envOr("LOREKEEP_PROVIDER", providerOllama),
		"embedding provider: fake or ollama; defaults to LOREKEEP_PROVIDER")
	o := flags.String("out", filepath.Join(envOr("LOREKEEP_DATA_DIR", "data"), worldIndexFile), "world index to write")
	if err := flags.Parse(args); err != nil {
		return "", "", "", err
	}
	// flag stops at the first argument that is not a flag: the directory.
	if flags.NArg() > 0 {
		dir = flags.Arg(0)
		if err := flags.Parse(flags.Args()[1:]); err != nil {
			return "", "", "", err
		}
	}
	if dir == "" || flags.NArg() > 0 {
		return "", "", "", errors.New(worldUsage)
	}
	return dir, *p, *o, nil
}

// writeIndex builds the index at path from entries.
func writeIndex(ctx context.Context, path string, entries []lore.Entry, e embed.Embedder, contentHash string) error {
	return session.WriteWorldIndex(path, func(db *sql.DB) error {
		return lore.Build(ctx, db, entries, e, contentHash)
	})
}

// embedder is the embedding model of provider: the fake one, or the Ollama
// model LOREKEEP_EMBED_MODEL names at LOREKEEP_LLM_BASE_URL, which serve's
// rules check.
func embedder(provider string) (embed.Embedder, error) {
	cfg := config{provider: provider, baseURL: envOr("LOREKEEP_LLM_BASE_URL", defaultBaseURL)}
	if err := cfg.checkProvider(); err != nil {
		return nil, err
	}
	if provider == providerFake {
		return embed.NewFake(fakeEmbedDim), nil
	}
	return embed.NewOllama(cfg.baseURL, envOr("LOREKEEP_EMBED_MODEL", defaultEmbedModel)), nil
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

// loadWorld loads the world in dir with its lore attached, and the lore
// entries, and refuses a world with an error-level problem, so neither the
// server nor world build uses a world that `world validate` rejects.
func loadWorld(dir string) (*world.Definition, []lore.Entry, error) {
	def, entries, problems, err := checkWorld(dir)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range problems {
		if !p.Warning {
			return nil, nil, fmt.Errorf("world %s: %s (run lorekeep world validate %s)", dir, p, dir)
		}
	}
	return def, entries, nil
}

// checkWorld loads the world and the lore in dir, attaches the lore and
// returns the entries and the problems of both. Lore goes first because a
// trigger may name an entry (Q-24).
func checkWorld(dir string) (*world.Definition, []lore.Entry, []world.Problem, error) {
	fsys := os.DirFS(dir)
	def, err := world.Load(fsys)
	if err != nil {
		return nil, nil, nil, err
	}
	entries, err := lore.LoadEntries(fsys)
	if err != nil {
		return nil, nil, nil, err
	}
	files, err := canaryTexts(fsys)
	if err != nil {
		return nil, nil, nil, err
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
	return def, entries, append(problems, world.Validate(def)...), nil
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
