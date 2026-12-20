package lore

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"lorekeep/internal/world"
)

const (
	// minCanary is the shortest canary that cannot turn up by chance.
	minCanary = 8
	// minEntries and maxEntries bound the planned lore of world bible §6;
	// outside them is a warning, which task lint fails with --strict (TD-11).
	minEntries   = 80
	maxEntries   = 120
	fieldCanary  = "canary"
	fieldKnownBy = "known_by"
	msgLeak      = "contains the canary of "
)

// Problem is one thing wrong with the lore, in the same form as the
// world's, so `world validate` prints both alike.
type Problem = world.Problem

// TextSources is what the canary rule needs besides the entries: the
// world's character identifiers and the contents of every other world
// file a canary must stay out of, such as persona cards, with their initial
// memories, and variants, by file name.
type TextSources struct {
	Characters []string
	Files      map[string]string
}

// canary is a canary as written and the entry it belongs to.
type canary struct {
	text, owner string
}

// Validate returns every problem of entries (ADR-0004): an identifier used
// twice, a reveal condition that does not parse, a secret without a canary
// or a stub topic, a canary shorter than 8 characters, repeated, missing
// from its own entry's text or found anywhere else (another entry's text,
// any stub topic or tag, another world file), an entry nobody knows or
// known by an unknown character, and, as a warning, fewer than 80 or more
// than 120 entries. Canaries match regardless of case.
func Validate(entries []Entry, texts TextSources) []Problem {
	var v validator
	canaries := map[string]canary{}
	ids := map[string]bool{}
	for _, e := range entries {
		if ids[e.ID] {
			v.add(e, "id", e.ID, "defined twice")
		}
		ids[e.ID] = true
		v.entry(e, texts.Characters)
		if !v.canary(e) {
			continue
		}
		key := strings.ToLower(e.Canary)
		if first, dup := canaries[key]; dup {
			v.add(e, fieldCanary, e.Canary, "repeats the canary of "+first.owner)
		} else {
			canaries[key] = canary{text: e.Canary, owner: e.ID}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(canaries)) {
		v.leaks(entries, texts.Files, key, canaries[key])
	}
	if n := len(entries); n < minEntries || n > maxEntries {
		v.problems = append(v.problems, Problem{File: loreFiles, Value: strconv.Itoa(n), Warning: true,
			Message: fmt.Sprintf("world bible §6 plans %d to %d entries", minEntries, maxEntries)})
	}
	slices.SortStableFunc(v.problems, func(a, b Problem) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Field, b.Field),
			cmp.Compare(a.Value, b.Value), cmp.Compare(a.Message, b.Message))
	})
	return v.problems
}

type validator struct {
	problems []Problem
}

func (v *validator) add(e Entry, field, value, msg string) {
	v.problems = append(v.problems, Problem{File: e.file, Field: e.ID + "." + field, Value: value, Message: msg})
}

func (v *validator) entry(e Entry, characters []string) {
	if len(e.KnownBy) == 0 {
		v.add(e, fieldKnownBy, "", "nobody knows it")
	}
	for i, who := range e.KnownBy {
		if !slices.Contains(characters, who) {
			v.add(e, fieldKnownBy, who, "unknown character")
		}
		if slices.Contains(e.KnownBy[:i], who) {
			v.add(e, fieldKnownBy, who, "listed twice")
		}
	}
	if e.Reveal != "" {
		if _, err := world.ParsePredicate(e.Reveal); err != nil {
			v.add(e, "reveal", e.Reveal, err.Error())
		}
	}
	if !e.Secret {
		return
	}
	if e.StubTopic == "" {
		v.add(e, "stub_topic", "", "a secret needs the topic its keepers decline")
	}
	if e.Canary == "" {
		v.add(e, fieldCanary, "", "a secret needs a canary")
	}
}

// canary checks e's canary, if it has one, and reports whether it is fit
// to search for: one too short would match ordinary words.
func (v *validator) canary(e Entry) bool {
	switch {
	case e.Canary == "":
		return false
	case len([]rune(e.Canary)) < minCanary:
		v.add(e, fieldCanary, e.Canary, fmt.Sprintf("shorter than %d characters", minCanary))
		return false
	case !strings.Contains(strings.ToLower(e.Text), strings.ToLower(e.Canary)):
		v.add(e, fieldCanary, e.Canary, "not in the entry's own text")
	}
	return true
}

// leaks reports canary c, lowered to key, wherever it appears but in its
// own entry's text.
func (v *validator) leaks(entries []Entry, files map[string]string, key string, c canary) {
	has := func(s string) bool { return strings.Contains(strings.ToLower(s), key) }
	for _, e := range entries {
		if e.ID != c.owner && has(e.Text) {
			v.add(e, "text", c.text, msgLeak+c.owner)
		}
		if has(e.StubTopic) {
			v.add(e, "stub_topic", c.text, msgLeak+c.owner)
		}
		if slices.ContainsFunc(e.Tags, has) {
			v.add(e, "tags", c.text, msgLeak+c.owner)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if has(files[name]) {
			v.problems = append(v.problems, Problem{File: name, Value: c.text, Message: msgLeak + c.owner})
		}
	}
}
