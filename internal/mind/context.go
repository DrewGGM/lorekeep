package mind

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"lorekeep/internal/graph"
	"lorekeep/internal/llm"
	"lorekeep/internal/lore"
	"lorekeep/internal/session"
	"lorekeep/internal/trace"
	"lorekeep/internal/world"
)

// The per-call token budget of architecture section 6, by section.
const (
	relationsCap = 100
	memoriesCap  = 700
	loreCap      = 300
	windowCap    = 400
	// promptBudget is the whole decision prompt.
	promptBudget = 2250
	maxMemories  = 8
	maxLore      = 3
	windowTurns  = 6
)

const (
	// charsPerToken is the conservative estimate of architecture section 6,
	// used until a model's measured ratio is locked (T-016); every ratio
	// measured so far is higher, so it overcounts.
	charsPerToken = 3.2
	// bulletTokens is the most a list line's "- " and line break add to
	// the estimate of its text.
	bulletTokens = 1
	// replyRunes bounds a past reply quoted in the window: 120 tokens of
	// speech, with room to spare.
	replyRunes = 600
	// queryEmbedTimeout is the limit quality-baseline section 4 gives the
	// query's embedding.
	queryEmbedTimeout = 2 * time.Second
)

// Exchange is one past turn of the dialogue window.
type Exchange struct {
	Player, Reply string
}

// ContextInput is what goes into a character's prompt. Memories and Lore
// run best first and lose their last when cut; Window runs oldest first and
// loses its first; Relations are only fitted to their cap and Stubs are
// never cut. Memories hold player text already quoted by Observe (AD-6);
// Line and the window's player text are raw and quoted here.
type ContextInput struct {
	Character   world.Character
	Scene       string
	Relations   []string
	Memories    []string
	MemoryLimit MemoryLimit
	Lore        []string
	Stubs       []string
	Window      []Exchange
	Line        string
}

// Prompt is an assembled context: the system message both calls of a turn
// share, then the player's line, quoted.
type Prompt struct {
	Shared, Line llm.Message
}

// Usage is the estimated tokens of each section of a turn's prompt, an
// upper bound of the estimate of the decision prompt: Instructions counts
// the shared instructions and the longer of the two phases' own. The speech
// call adds the outcome of the decision on top (architecture section 6).
type Usage struct {
	Persona, Instructions, Scene, Relations, Memories, Lore, Window, Line int
}

// Total is the whole prompt.
func (u Usage) Total() int {
	return u.Persona + u.Instructions + u.Scene + u.Relations + u.Memories + u.Lore + u.Window + u.Line
}

// EstimateTokens is how many tokens text takes at charsPerToken characters
// each, rounded up.
func EstimateTokens(text string, charsPerToken float64) int {
	return int(math.Ceil(float64(utf8.RuneCountInString(text)) / charsPerToken))
}

// estimate is EstimateTokens at the ratio the turn uses.
func estimate(text string) int {
	return EstimateTokens(text, charsPerToken)
}

// Assemble builds the prompt from in, stable sections first so that the
// inference server can reuse the prefix across turns (ADR-0002): persona,
// instructions, scene, relations, memories, lore, the dialogue window, and
// last the player's line. Each list is fitted to its section's cap, the
// memories as in.MemoryLimit says; then, while the whole passes the
// 2,250-token budget, the lowest lore entry goes, then the lowest memory,
// then the oldest turn of the window. The persona, the instructions and
// memories kept with MemoriesAll are never cut.
func Assemble(in ContextInput) (Prompt, Usage) {
	persona := personaText(in.Character)
	line := quotePlayer(in.Line)
	u := Usage{
		Persona:      cost(persona),
		Instructions: cost(sharedInstructions) + max(cost(decisionInstructions), cost(speechInstructions)),
		Scene:        cost(in.Scene),
		Line:         cost(line),
	}
	stubs := stubLines(in.Stubs)
	memN, memCap := maxMemories, memoriesCap
	switch in.MemoryLimit {
	case MemoriesByTokens:
		memN = len(in.Memories)
	case MemoriesAll:
		memN, memCap = len(in.Memories), math.MaxInt
	case MemoriesRanked:
	}
	c := sections{
		keepMemories: in.MemoryLimit == MemoriesAll,
		relations:    fit(bullets(in.Relations), relationsHeader, relationsCap, len(in.Relations)),
		memories:     fit(bullets(in.Memories), memoriesHeader+memoriesFooter, memCap, memN),
		entries:      fit(bullets(in.Lore), loreHeader+strings.Join(stubs, ""), loreCap, maxLore),
		stubs:        stubs,
		window:       fitNewest(exchanges(in.Window), windowHeader+windowFooter, windowCap, windowTurns),
	}
	c.measure(&u)
	for u.Total() > promptBudget && c.cutOne() {
		c.measure(&u)
	}
	parts := append([]string{persona, sharedInstructions, in.Scene}, c.blocks()...)
	return Prompt{
		Shared: llm.Message{Role: roleSystem, Content: strings.Join(nonEmpty(parts), sectionSep)},
		Line:   llm.Message{Role: roleUser, Content: line},
	}, u
}

// cost is the tokens text takes in the prompt, with the separator after it.
func cost(text string) int {
	if text == "" {
		return 0
	}
	return estimate(text + sectionSep)
}

// fit keeps, in order, up to n of lines that fit within limit together with
// the section's fixed text, passing over a line too long for what is left.
func fit(lines []string, fixedText string, limit, n int) []string {
	used := cost(fixedText)
	var out []string
	for _, l := range lines {
		if len(out) >= n {
			break
		}
		if c := estimate(l); used+c <= limit {
			out = append(out, l)
			used += c
		}
	}
	return out
}

// fitNewest keeps the newest of lines, which run oldest first, up to n and
// within limit, stopping at the first that does not fit, so the window has
// no gap.
func fitNewest(lines []string, fixedText string, limit, n int) []string {
	used := cost(fixedText)
	start := len(lines)
	for start > 0 && len(lines)-start < n {
		c := estimate(lines[start-1])
		if used+c > limit {
			break
		}
		used += c
		start--
	}
	return lines[start:]
}

// sections are the lines of the sections after the uncut ones;
// keepMemories spares the memories from the budget's cut (arm B5).
type sections struct {
	relations, memories, entries, stubs, window []string
	keepMemories                                bool
}

// blockSet is each of those sections as it goes into the prompt.
type blockSet struct {
	relations, memories, lore, window string
}

func (c sections) blockSet() blockSet {
	return blockSet{
		relations: block(relationsHeader, c.relations, ""),
		memories:  block(memoriesHeader, c.memories, memoriesFooter),
		lore:      block(loreHeader, slices.Concat(c.entries, c.stubs), ""),
		window:    block(windowHeader, c.window, windowFooter),
	}
}

func (c sections) blocks() []string {
	b := c.blockSet()
	return []string{b.relations, b.memories, b.lore, b.window}
}

func (c sections) measure(u *Usage) {
	b := c.blockSet()
	u.Relations, u.Memories, u.Lore, u.Window = cost(b.relations), cost(b.memories), cost(b.lore), cost(b.window)
}

// cutOne drops the lowest lore entry, or else the lowest memory unless the
// memories are kept, or else the oldest turn of the window, and reports
// whether there was one to drop.
func (c *sections) cutOne() bool {
	switch {
	case len(c.entries) > 0:
		c.entries = c.entries[:len(c.entries)-1]
	case len(c.memories) > 0 && !c.keepMemories:
		c.memories = c.memories[:len(c.memories)-1]
	case len(c.window) > 0:
		c.window = c.window[1:]
	default:
		return false
	}
	return true
}

// block is a section of lines, each ending in a line break, between header
// and footer; nothing when there are no lines.
func block(header string, lines []string, footer string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.TrimSuffix(header+strings.Join(lines, "")+footer, lineBreak)
}

// nonEmpty is parts without the empty ones.
func nonEmpty(parts []string) []string {
	return slices.DeleteFunc(slices.Clone(parts), func(p string) bool { return p == "" })
}

// gather collects the context of the turn's character: the query embedded
// from the line, the interlocutor and the place; the memories and the lore
// it may tell, best first, with a stub for each entry it holds back; its
// ties to the traveller and to what the line names; and the window. Reading
// the memories marks them accessed, so this runs in a transaction of its
// own, kept even if the turn then fails (Q-32).
func (t *turn) gather(ctx context.Context) (ContextInput, error) {
	who := world.EntityID(t.in.CharacterID)
	q, relevant := t.embedQuery(ctx)
	t.span.Mark(trace.Embed)
	in := ContextInput{Character: t.world.Characters[who], Scene: scene(t.state, who), Line: t.in.Text}
	err := t.sess.Tx(ctx, func(tx *sql.Tx) error { return t.retrieve(tx, &in, q, relevant) })
	if err != nil {
		return ContextInput{}, fmt.Errorf("turn %s: retrieve: %w", t.in.TurnID, err)
	}
	return in, nil
}

// embedQuery embeds the query within its limit. If that fails, the turn
// goes on without relevance (quality-baseline section 4): the query is a
// zero vector, which scores every memory alike on relevance, so recency
// and importance rank them, and relevant is false, so no lore entry is
// ranked and only stubs remain.
func (t *turn) embedQuery(ctx context.Context) (q []float32, relevant bool) {
	ctx, cancel := context.WithTimeout(ctx, queryEmbedTimeout)
	defer cancel()
	vecs, err := t.embedder.Embed(ctx, []string{t.query()})
	if err != nil || len(vecs) != 1 || len(vecs[0]) != t.lore.Dim {
		return make([]float32, t.lore.Dim), false
	}
	return vecs[0], true
}

// query is what the turn's retrieval looks for: the line, cleaned, who
// says it and where (architecture section 8).
func (t *turn) query() string {
	place := t.world.Places[t.state.Positions[world.EntityID(t.in.CharacterID)]]
	return strings.Join([]string{cleanPlayerText(t.in.Text), travellerName, place.Name}, lineBreak)
}

// retrieve fills in the parts of in that the session database holds.
// Memories and window replies that hold a mark of an entry the character
// holds back now, told while it could and withdrawn since, are left out.
func (t *turn) retrieve(tx *sql.Tx, in *ContextInput, q []float32, relevant bool) error {
	who := t.in.CharacterID
	g := graph.NewReader(tx)
	held, err := t.retrieveLore(g, in, q, relevant)
	if err != nil {
		return err
	}
	mems, limit, err := t.memories(tx, q)
	if err != nil {
		return err
	}
	in.MemoryLimit = limit
	for _, m := range mems {
		if !held.in(m) {
			in.Memories = append(in.Memories, m)
		}
	}
	edges, err := g.Neighborhood(who, append([]string{string(world.Player)}, t.aliases.Mentioned(t.in.Text)...))
	if err != nil {
		return err
	}
	in.Relations = graph.Render(edges, t.names)
	turns, err := session.RecentTurns(tx, who, windowTurns)
	if err != nil {
		return err
	}
	for _, r := range turns {
		if !held.in(r.Speech) {
			in.Window = append(in.Window, Exchange{Player: r.PlayerText, Reply: r.Speech})
		}
	}
	return nil
}

// retrieveLore fills in the stubs and then the lore entries, which share
// one section; only the text and the topic reach the prompt, since a lore
// identifier names its secret (Q-30). Without a relevant query there are
// stubs only. It returns the marks of the entries held back.
func (t *turn) retrieveLore(g graph.Reader, in *ContextInput, q []float32, relevant bool) (marks, error) {
	rc, err := t.revealContext(g)
	if err != nil {
		return nil, err
	}
	stubs, err := t.lore.Stubs(g, t.in.CharacterID, rc)
	if err != nil {
		return nil, err
	}
	for _, s := range stubs {
		in.Stubs = append(in.Stubs, s.Topic)
	}
	if !relevant {
		return t.heldMarks(rc), nil
	}
	left := loreCap - cost(loreHeader+strings.Join(stubLines(in.Stubs), "")) - maxLore*bulletTokens
	entries, err := t.lore.Retrieve(g, t.in.CharacterID, q, rc, maxLore, left)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		in.Lore = append(in.Lore, e.Text)
	}
	return t.heldMarks(rc), nil
}

// revealContext answers, for each entry the character knows, whether the
// engine lets it tell it now.
func (t *turn) revealContext(g graph.Reader) (lore.RevealContext, error) {
	who := world.EntityID(t.in.CharacterID)
	known, err := g.KnownLore(string(who))
	if err != nil {
		return lore.RevealContext{}, err
	}
	rc := lore.RevealContext{Satisfied: map[string]bool{}}
	for _, id := range known {
		rc.Satisfied[id] = world.CanReveal(t.state, who, world.LoreID(id))
	}
	return rc, nil
}

// marks are the identifiers and canaries of entries, lower-cased.
type marks []string

// heldMarks are the marks of the entries rc holds back.
func (t *turn) heldMarks(rc lore.RevealContext) marks {
	var out marks
	for id, ok := range rc.Satisfied {
		if ok {
			continue
		}
		out = append(out, strings.ToLower(id))
		if e, found := t.loreByID[id]; found && e.Canary != "" {
			out = append(out, strings.ToLower(e.Canary))
		}
	}
	return out
}

// in reports whether text holds any of m.
func (m marks) in(text string) bool {
	lower := strings.ToLower(text)
	return slices.ContainsFunc(m, func(mark string) bool { return strings.Contains(lower, mark) })
}

// entityNames is how a prompt calls each identifier of def.
func entityNames(def *world.Definition) map[string]string {
	names := map[string]string{string(world.Player): travellerName}
	for id, c := range def.Characters {
		names[string(id)] = c.Name
	}
	for id, p := range def.Places {
		names[string(id)] = p.Name
	}
	for id, it := range def.Items {
		names[string(id)] = it.Name
	}
	return names
}
