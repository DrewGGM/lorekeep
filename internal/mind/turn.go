package mind

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"lorekeep/internal/embed"
	"lorekeep/internal/llm"
	"lorekeep/internal/lore"
	"lorekeep/internal/session"
	"lorekeep/internal/trace"
	"lorekeep/internal/world"
)

// Errors Turn returns before calling the model or emitting anything.
var (
	// ErrCharacterNotPresent means the character is not where the player
	// is, or does not exist.
	ErrCharacterNotPresent = errors.New("character not present")
	// ErrTurnExists means the session already has a turn with this
	// identifier. Running it again would apply its actions twice.
	ErrTurnExists = errors.New("turn identifier already used")

	// errDecisionTimeout is a decision that did not arrive within its
	// limit; the turn ends with a fallback line instead.
	errDecisionTimeout = errors.New("decision timed out")
)

// Token caps of ADR-0002, then the names that api/openapi.yaml and the turn
// table use.
const (
	decisionMaxTokens = 60
	speechMaxTokens   = 120
	// turnMinutes is how far a conversational turn moves the clock (AD-3).
	turnMinutes = 10
	// maxProposals matches the maxItems that world.DecisionSchema sets.
	maxProposals = 2

	eventDecision    = "decision"
	eventSpeechDelta = "speech.delta"
	eventState       = "state"
	eventDone        = "done"

	statusRunning = "running"
	statusDone    = "done"
	statusFailed  = "failed"
	statusTimeout = "timeout"

	// The limits of FR-24 and quality-baseline section 4: the decision has
	// 4 s, the whole turn 12 s.
	defaultDecisionTimeout = 4 * time.Second
	defaultTurnTimeout     = 12 * time.Second

	rejSchemaInvalid = "SCHEMA_INVALID"
	// rejUnknownAction is the engine's code for a type outside the catalog.
	rejUnknownAction = "UNKNOWN_ACTION"
)

// Deps is what a Mind needs: the loaded world, its lore index and the model
// that embedded it, the chat model, the database that receives one trace
// row per turn (app.db) and the open sessions, where the background work
// finds its session. DecisionTimeout and TurnTimeout, if zero, are the 4 s
// and 12 s of FR-24; tests shorten them. InlineBackground runs a turn's
// background work inside the turn, before done, which the fake provider
// needs to be deterministic (Q-35).
type Deps struct {
	World            *world.Definition
	Lore             *lore.Index
	Embedder         embed.Embedder
	LLM              llm.Client
	TraceDB          *sql.DB
	Sessions         Sessions
	DecisionTimeout  time.Duration
	TurnTimeout      time.Duration
	InlineBackground bool
}

// Mind runs turns. It is safe for concurrent use by turns of different
// sessions.
type Mind struct {
	world            *world.Definition
	aliases          Aliases
	names            map[string]string
	lore             *lore.Index
	loreByID         map[string]lore.Entry
	embedder         embed.Embedder
	llm              llm.Client
	traceDB          *sql.DB
	sessions         Sessions
	bg               *background
	inlineBackground bool
	// characters are the identifiers of every character, the owners whose
	// new memories a turn queues.
	characters                   []string
	decisionTimeout, turnTimeout time.Duration
}

// New returns a Mind over d.
func New(d Deps) *Mind {
	m := &Mind{world: d.World, aliases: NewAliases(d.World), names: entityNames(d.World), lore: d.Lore,
		loreByID: map[string]lore.Entry{}, embedder: d.Embedder, llm: d.LLM, traceDB: d.TraceDB,
		sessions: d.Sessions, bg: newBackground(), inlineBackground: d.InlineBackground,
		decisionTimeout: d.DecisionTimeout, turnTimeout: d.TurnTimeout}
	for _, id := range slices.Sorted(maps.Keys(d.World.Characters)) {
		m.characters = append(m.characters, string(id))
	}
	for _, e := range d.Lore.Entries {
		m.loreByID[e.ID] = e
	}
	if m.decisionTimeout == 0 {
		m.decisionTimeout = defaultDecisionTimeout
	}
	if m.turnTimeout == 0 {
		m.turnTimeout = defaultTurnTimeout
	}
	return m
}

// TurnInput is the player speaking Text to CharacterID; TurnID is the
// client's key for the turn. A FillerReply makes it a filler turn, which an
// eval session asks for (T-042), with that reply as the speech.
type TurnInput struct {
	TurnID, CharacterID, Text string
	FillerReply               string
}

// StreamEvent is one event of the turn stream: Type is the SSE event name
// and Data its JSON payload, as api/openapi.yaml describes them.
type StreamEvent struct {
	Type string
	Data any
}

// TurnResult is what a finished turn left in the session.
type TurnResult struct {
	Seq      int
	Decision Decision
	Speech   string
}

// Decision is what the engine made of the model's proposals.
type Decision struct {
	Applied  []Proposal         `json:"applied"`
	Rejected []RejectedProposal `json:"rejected"`
}

// Proposal is an action as the decision schema and the API spell it.
type Proposal struct {
	Type     string `json:"type"`
	PlaceID  string `json:"place_id,omitempty"`
	ItemID   string `json:"item_id,omitempty"`
	To       string `json:"to,omitempty"`
	TargetID string `json:"target_id,omitempty"`
	LoreID   string `json:"lore_id,omitempty"`
	Delta    int    `json:"delta,omitempty"`
	Block    int    `json:"block,omitempty"`
	Blocks   int    `json:"blocks,omitempty"`
}

// RejectedProposal is a proposal the engine refused, or, with no Action, a
// decision that could not be read at all.
type RejectedProposal struct {
	Action       *Proposal `json:"action,omitempty"`
	Code         string    `json:"code"`
	Precondition string    `json:"precondition,omitempty"`
}

type speechText struct {
	Text string `json:"text"`
}

type turnDone struct {
	TurnID           string `json:"turn_id"`
	PromptTokens     int    `json:"prompt_tokens"`
	CompletionTokens int    `json:"completion_tokens"`
	TTFTMs           int64  `json:"ttft_ms"`
	TotalMs          int64  `json:"total_ms"`
}

// step is a state and the events that led to it, observed together (Q-20).
type step struct {
	state  world.State
	events []world.Event
}

// turn is the work of one Turn call. One span times every stage, so all
// durations come from the same clock readings.
type turn struct {
	*Mind
	sess  *session.Session
	in    TurnInput
	emit  func(StreamEvent)
	span  *trace.Span
	trace trace.TurnTrace
	state world.State
	row   session.TurnRow
	arm   sessionArm
}

// Turn runs the two-phase turn of ADR-0002: a schema-constrained decision,
// each proposal through world.Apply, state, events and their observations
// persisted in one transaction, then streamed speech that knows the outcome,
// and last the clock advanced by turnMinutes. It emits decision,
// speech.delta fragments, state and done, in that order. Every turn that
// gets past the presence check leaves a trace row, failed or not. A
// decision late by more than the decision limit ends the turn with a
// fallback line; a turn past the turn limit is cut wherever it is, with
// what the engine applied kept (FR-24).
func (m *Mind) Turn(ctx context.Context, sess *session.Session, in TurnInput, emit func(StreamEvent)) (TurnResult, error) {
	m.bg.turnStarted()
	defer m.bg.turnEnded()
	ctx, cancel := context.WithTimeout(ctx, m.turnTimeout)
	defer cancel()
	t := &turn{Mind: m, sess: sess, in: in, emit: emit, span: trace.Start(in.TurnID)}
	if err := t.begin(ctx); err != nil {
		return TurnResult{}, err
	}
	t.span.Mark(trace.Guard)
	res, err := t.play(ctx)
	switch {
	case err != nil:
		t.trace.Status = statusFailed
	case t.trace.Status == "":
		t.trace.Status = statusDone
	}
	tr := t.span.Finish(t.trace)
	// Recorded before done, so a turn whose trace is lost ends in an error
	// event rather than in a done that the figures never count.
	if recErr := trace.Record(context.WithoutCancel(ctx), m.traceDB, tr); recErr != nil || err != nil {
		return TurnResult{}, errors.Join(err, recErr)
	}
	queue := t.trace.Status == statusDone
	if queue && m.inlineBackground {
		m.EnqueueAfterTurn(sess.ID(), m.characters)
		m.drain(context.WithoutCancel(ctx), sess.ID())
	}
	emit(StreamEvent{Type: eventDone, Data: turnDone{
		TurnID:           in.TurnID,
		PromptTokens:     tr.PromptTokensDecide + tr.PromptTokensSpeak,
		CompletionTokens: tr.CompletionTokensDecide + tr.CompletionTokensSpeak,
		TTFTMs:           tr.Ms[trace.TTFT],
		TotalMs:          tr.Ms[trace.Total],
	}})
	if queue && !m.inlineBackground {
		// After done, so the player never waits for it.
		m.EnqueueAfterTurn(sess.ID(), m.characters)
	}
	return res, nil
}

// play runs the turn after the presence check: a filler one when the input
// carries a reply.
func (t *turn) play(ctx context.Context) (TurnResult, error) {
	if t.in.FillerReply != "" {
		return t.filler(ctx)
	}
	return t.run(ctx)
}

// run is the turn after the presence check, up to the state event.
func (t *turn) run(ctx context.Context) (TurnResult, error) {
	in, err := t.gather(ctx)
	if err != nil {
		return TurnResult{}, err
	}
	prompt, _ := Assemble(in)
	t.span.Mark(trace.Retrieve)
	d, mood, err := t.decide(ctx, prompt)
	if errors.Is(err, errDecisionTimeout) {
		return t.fallback(context.WithoutCancel(ctx))
	}
	if err != nil {
		return TurnResult{}, err
	}
	speech, err := t.speak(ctx, speechMessages(prompt, outcome(t.world, d, mood)))
	if err != nil {
		return TurnResult{}, errors.Join(err, t.finish(context.WithoutCancel(ctx), statusFailed, ""))
	}
	// The speech is out; its end is saved even if the client has left
	// or the turn limit passes now (Q-14).
	if err := t.finish(context.WithoutCancel(ctx), statusDone, speech); err != nil {
		return TurnResult{}, err
	}
	t.emit(StreamEvent{Type: eventState, Data: world.Visible(t.state, world.Player)})
	return TurnResult{Seq: t.row.Seq, Decision: d, Speech: speech}, nil
}

// begin loads the state and numbers the turn, and refuses a turn
// identifier already used and a character that is not with the player.
func (t *turn) begin(ctx context.Context) error {
	var seq int
	err := t.sess.Tx(ctx, func(tx *sql.Tx) error {
		_, found, err := session.GetTurn(tx, t.in.TurnID)
		if err != nil {
			return err
		}
		if found {
			return ErrTurnExists
		}
		if t.state, err = LoadState(tx, t.world); err != nil {
			return err
		}
		seq, err = session.NextTurnSeq(tx)
		return err
	})
	if err != nil {
		return fmt.Errorf("turn %s: %w", t.in.TurnID, err)
	}
	who := world.EntityID(t.in.CharacterID)
	if _, ok := t.world.Characters[who]; !ok || t.state.Positions[who] != t.state.Positions[world.Player] {
		return ErrCharacterNotPresent
	}
	t.state = t.state.BeginTurn(t.in.TurnID, []world.EntityID{world.Player, who})
	t.row = session.TurnRow{
		ID: t.in.TurnID, Seq: seq, CharacterID: t.in.CharacterID, PlayerText: t.in.Text,
		Status: statusRunning, CreatedAt: time.Now().Unix(),
	}
	var arm string
	t.arm, arm = armOf(t.sess)
	t.trace = trace.TurnTrace{SessionID: t.sess.ID(), Seq: seq, Arm: arm, PromptVersion: PromptVersion}
	return nil
}

// decide asks for the decision, applies it and persists the result, with
// what each character perceived of the player's line and of every proposal,
// before emitting it, so the client never sees a change that was not saved.
func (t *turn) decide(ctx context.Context, prompt Prompt) (Decision, string, error) {
	who := world.EntityID(t.in.CharacterID)
	decideCtx, cancel := context.WithTimeout(ctx, t.decisionTimeout)
	defer cancel()
	res, err := t.llm.Chat(decideCtx, llm.ChatRequest{
		Messages:    decisionMessages(prompt),
		Schema:      world.DecisionSchema(t.state, who),
		MaxTokens:   decisionMaxTokens,
		Temperature: 0,
		Priority:    llm.Interactive,
	}, nil)
	if err != nil && ctx.Err() == nil && errors.Is(decideCtx.Err(), context.DeadlineExceeded) {
		// The trace times the wait the player had, not an instant.
		t.span.Mark(trace.Decide)
		return Decision{}, "", errDecisionTimeout
	}
	if err != nil {
		return Decision{}, "", fmt.Errorf("turn %s: decision: %w", t.in.TurnID, err)
	}
	t.span.Mark(trace.Decide)
	t.trace.Model = res.Model
	t.trace.PromptTokensDecide, t.trace.CompletionTokensDecide = res.PromptTokens, res.CompletionTokens
	proposals, mood, ok := parseDecision(res.Text)
	t.trace.Proposals = len(proposals)
	d := Decision{Applied: []Proposal{}, Rejected: []RejectedProposal{}}
	if !ok {
		d.Rejected = append(d.Rejected, RejectedProposal{Code: rejSchemaInvalid})
	}
	events, steps := t.apply(&d, proposals)
	for _, r := range d.Rejected {
		t.trace.Rejections = append(t.trace.Rejections, r.Code)
	}
	if err := t.commit(ctx, d, events, steps); err != nil {
		return Decision{}, "", fmt.Errorf("turn %s: persist decision: %w", t.in.TurnID, err)
	}
	return d, mood, nil
}

// commit persists the decision d with the state, the engine's events and
// what each character perceived, and then emits it.
func (t *turn) commit(ctx context.Context, d Decision, events []world.Event, steps []step) error {
	// Decision holds only strings, ints and slices of them.
	raw, _ := json.Marshal(d)
	t.row.Decision = string(raw)
	err := t.sess.Tx(ctx, func(tx *sql.Tx) error {
		if err := errors.Join(SaveState(tx, t.state, events, t.in.TurnID), session.SaveTurn(tx, t.row)); err != nil {
			return err
		}
		return t.observe(tx, steps)
	})
	if err != nil {
		return err
	}
	t.span.Mark(trace.Engine)
	t.emit(StreamEvent{Type: eventDecision, Data: d})
	return nil
}

// apply runs each proposal through the engine, recording the outcome in d.
// It returns the engine's events and the steps to observe: the player's
// line first, then each proposal with the state it left.
func (t *turn) apply(d *Decision, proposals []Proposal) ([]world.Event, []step) {
	who := world.EntityID(t.in.CharacterID)
	var events []world.Event
	steps := []step{{state: t.state, events: []world.Event{saidEvent(t.state, who, t.in.Text)}}}
	for _, p := range proposals {
		next, evs, rej := world.Apply(t.state, p.action(who))
		if rej != nil {
			r := RejectedProposal{Action: &p, Code: string(rej.Code), Precondition: rej.Precondition}
			d.Rejected = append(d.Rejected, r)
			steps = append(steps, step{state: t.state, events: []world.Event{rejectedEvent(t.state, who, r)}})
			continue
		}
		t.state, events = next, append(events, evs...)
		steps = append(steps, step{state: next, events: evs})
		d.Applied = append(d.Applied, p)
	}
	return events, steps
}

func (t *turn) speak(ctx context.Context, msgs []llm.Message) (string, error) {
	var sb strings.Builder
	res, err := t.llm.Chat(ctx, llm.ChatRequest{Messages: msgs, MaxTokens: speechMaxTokens, Priority: llm.Interactive},
		func(frag string) {
			if sb.Len() == 0 {
				t.span.Mark(trace.TTFT)
			}
			sb.WriteString(frag)
			t.emit(StreamEvent{Type: eventSpeechDelta, Data: speechText{Text: frag}})
		})
	if err != nil {
		return "", fmt.Errorf("turn %s: speech: %w", t.in.TurnID, err)
	}
	t.span.Mark(trace.Speak)
	t.trace.PromptTokensSpeak, t.trace.CompletionTokensSpeak = res.PromptTokens, res.CompletionTokens
	return res.Text, nil
}

// finish records how the turn ended. A done turn also advances the clock,
// with the moves of a block boundary it crosses persisted and observed. A
// failed one keeps what decide persisted, effects and observations, and
// leaves the clock alone (architecture section 12, Q-23).
func (t *turn) finish(ctx context.Context, status, speech string) error {
	t.row.Status, t.row.Speech = status, speech
	next, ticked := t.state, []world.Event(nil)
	if status == statusDone {
		next, ticked = world.Tick(t.state, turnMinutes)
	}
	err := t.sess.Tx(ctx, func(tx *sql.Tx) error {
		if err := session.SaveTurn(tx, t.row); err != nil || status != statusDone {
			return err
		}
		if err := SaveState(tx, next, ticked, t.in.TurnID); err != nil {
			return err
		}
		return t.observe(tx, []step{{state: next, events: ticked}})
	})
	if err != nil {
		return fmt.Errorf("turn %s: finish: %w", t.in.TurnID, err)
	}
	t.state = next
	return nil
}

func (t *turn) observe(tx *sql.Tx, steps []step) error {
	for _, st := range steps {
		if err := Observe(tx, st.state, st.events, t.aliases); err != nil {
			return err
		}
	}
	return nil
}

// parseDecision reads the model's decision. It is unreadable when it is not
// one JSON object, has a field the schema lacks, misses actions or mood,
// has too many actions or a mood outside the schema's list. Action types,
// identifiers and preconditions are left to the engine.
func parseDecision(text string) ([]Proposal, string, bool) {
	var out struct {
		Actions *[]Proposal `json:"actions"`
		Mood    string      `json:"mood"`
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if dec.Decode(&out) != nil || !errors.Is(dec.Decode(&struct{}{}), io.EOF) ||
		out.Actions == nil || len(*out.Actions) > maxProposals || !world.IsMood(out.Mood) {
		return nil, "", false
	}
	return *out.Actions, out.Mood, true
}

// action is p performed by actor. The actor always comes from the server.
func (p Proposal) action(actor world.EntityID) world.Action {
	return world.Action{
		Type: world.ActionType(p.Type), Actor: actor, Place: world.PlaceID(p.PlaceID), Item: world.ItemID(p.ItemID),
		To: world.EntityID(p.To), Target: world.EntityID(p.TargetID), Delta: p.Delta, Lore: world.LoreID(p.LoreID),
		Block: p.Block, Blocks: p.Blocks,
	}
}
