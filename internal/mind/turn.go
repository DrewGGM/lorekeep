package mind

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"lorekeep/internal/llm"
	"lorekeep/internal/session"
	"lorekeep/internal/world"
)

// ErrCharacterNotPresent means the character is not where the player is, or
// does not exist. Turn returns it before calling the model or emitting.
var ErrCharacterNotPresent = errors.New("character not present")

// Token caps of ADR-0002, then the names that api/openapi.yaml and the turn
// table use.
const (
	decisionMaxTokens = 60
	speechMaxTokens   = 120
	// maxProposals matches the maxItems that world.DecisionSchema sets.
	maxProposals = 2

	eventDecision    = "decision"
	eventSpeechDelta = "speech.delta"
	eventState       = "state"
	eventDone        = "done"

	statusRunning = "running"
	statusDone    = "done"
	statusFailed  = "failed"

	rejSchemaInvalid = "SCHEMA_INVALID"
)

// Deps is what a Mind needs: the loaded world and the chat model.
type Deps struct {
	World *world.Definition
	LLM   llm.Client
}

// Mind runs turns. It is safe for concurrent use by turns of different
// sessions.
type Mind struct {
	world *world.Definition
	llm   llm.Client
}

// New returns a Mind over d.
func New(d Deps) *Mind {
	return &Mind{world: d.World, llm: d.LLM}
}

// TurnInput is the player speaking Text to CharacterID; TurnID is the
// client's key for the turn.
type TurnInput struct {
	TurnID, CharacterID, Text string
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

// turn is the work of one Turn call.
type turn struct {
	*Mind
	sess  *session.Session
	in    TurnInput
	emit  func(StreamEvent)
	start time.Time
	state world.State
	row   session.TurnRow
	done  turnDone
}

// Turn runs the two-phase turn of ADR-0002: a schema-constrained decision,
// each proposal through world.Apply, state and events persisted in one
// transaction, then streamed speech that knows the outcome. It emits
// decision, speech.delta fragments, state and done, in that order.
func (m *Mind) Turn(ctx context.Context, sess *session.Session, in TurnInput, emit func(StreamEvent)) (TurnResult, error) {
	t := &turn{Mind: m, sess: sess, in: in, emit: emit, start: time.Now()}
	t.done.TurnID = in.TurnID
	if err := t.begin(ctx); err != nil {
		return TurnResult{}, err
	}
	shared := prefix(t.state, m.world.Characters[world.EntityID(in.CharacterID)])
	d, mood, err := t.decide(ctx, shared)
	if err != nil {
		return TurnResult{}, err
	}
	speech, err := t.speak(ctx, speechMessages(shared, d, mood, in.Text))
	if err != nil {
		return TurnResult{}, errors.Join(err, t.finish(context.WithoutCancel(ctx), statusFailed, ""))
	}
	if err := t.finish(ctx, statusDone, speech); err != nil {
		return TurnResult{}, err
	}
	emit(StreamEvent{Type: eventState, Data: world.Visible(t.state, world.Player)})
	t.done.TotalMs = time.Since(t.start).Milliseconds()
	emit(StreamEvent{Type: eventDone, Data: t.done})
	return TurnResult{Seq: t.row.Seq, Decision: d, Speech: speech}, nil
}

// begin loads the state and numbers the turn, and refuses a character that
// is not with the player.
func (t *turn) begin(ctx context.Context) error {
	var seq int
	err := t.sess.Tx(ctx, func(tx *sql.Tx) error {
		var err error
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
	t.state.Turn = world.TurnScope{
		ID:            t.in.TurnID,
		Participants:  map[world.EntityID]bool{world.Player: true, who: true},
		TrustAdjusted: map[world.EntityID]bool{},
	}
	t.row = session.TurnRow{
		ID: t.in.TurnID, Seq: seq, CharacterID: t.in.CharacterID, PlayerText: t.in.Text,
		Status: statusRunning, CreatedAt: t.start.Unix(),
	}
	return nil
}

// decide asks for the decision, applies it and persists the result before
// emitting it, so the client never sees a change that was not saved.
func (t *turn) decide(ctx context.Context, shared llm.Message) (Decision, string, error) {
	who := world.EntityID(t.in.CharacterID)
	res, err := t.llm.Chat(ctx, llm.ChatRequest{
		Messages:    decisionMessages(shared, t.in.Text),
		Schema:      world.DecisionSchema(t.state, who),
		MaxTokens:   decisionMaxTokens,
		Temperature: 0,
		Priority:    llm.Interactive,
	}, nil)
	if err != nil {
		return Decision{}, "", fmt.Errorf("turn %s: decision: %w", t.in.TurnID, err)
	}
	t.count(res)
	proposals, mood, ok := parseDecision(res.Text)
	d := Decision{Applied: []Proposal{}, Rejected: []RejectedProposal{}}
	if !ok {
		d.Rejected = append(d.Rejected, RejectedProposal{Code: rejSchemaInvalid})
	}
	var events []world.Event
	for _, p := range proposals {
		next, evs, rej := world.Apply(t.state, p.action(who))
		if rej != nil {
			d.Rejected = append(d.Rejected, RejectedProposal{Action: &p, Code: string(rej.Code), Precondition: rej.Precondition})
			continue
		}
		t.state, events = next, append(events, evs...)
		d.Applied = append(d.Applied, p)
	}
	// Decision holds only strings, ints and slices of them.
	raw, _ := json.Marshal(d)
	t.row.Decision = string(raw)
	err = t.sess.Tx(ctx, func(tx *sql.Tx) error {
		return errors.Join(SaveState(tx, t.state, events, t.in.TurnID), session.SaveTurn(tx, t.row))
	})
	if err != nil {
		return Decision{}, "", fmt.Errorf("turn %s: persist decision: %w", t.in.TurnID, err)
	}
	t.emit(StreamEvent{Type: eventDecision, Data: d})
	return d, mood, nil
}

func (t *turn) speak(ctx context.Context, msgs []llm.Message) (string, error) {
	var sb strings.Builder
	res, err := t.llm.Chat(ctx, llm.ChatRequest{Messages: msgs, MaxTokens: speechMaxTokens, Priority: llm.Interactive},
		func(frag string) {
			if sb.Len() == 0 {
				t.done.TTFTMs = time.Since(t.start).Milliseconds()
			}
			sb.WriteString(frag)
			t.emit(StreamEvent{Type: eventSpeechDelta, Data: speechText{Text: frag}})
		})
	if err != nil {
		return "", fmt.Errorf("turn %s: speech: %w", t.in.TurnID, err)
	}
	t.count(res)
	return res.Text, nil
}

// finish records how the turn ended. A failed turn keeps the effects the
// engine already persisted (architecture section 12).
func (t *turn) finish(ctx context.Context, status, speech string) error {
	t.row.Status, t.row.Speech = status, speech
	err := t.sess.Tx(ctx, func(tx *sql.Tx) error { return session.SaveTurn(tx, t.row) })
	if err != nil {
		return fmt.Errorf("turn %s: finish: %w", t.in.TurnID, err)
	}
	return nil
}

func (t *turn) count(res llm.ChatResult) {
	t.done.PromptTokens += res.PromptTokens
	t.done.CompletionTokens += res.CompletionTokens
}

// parseDecision reads the model's decision. Anything the schema would not
// allow (malformed JSON, unknown fields, too many actions) is unreadable;
// identifiers and preconditions are left to the engine.
func parseDecision(text string) ([]Proposal, string, bool) {
	var out struct {
		Actions []Proposal `json:"actions"`
		Mood    string     `json:"mood"`
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil || len(out.Actions) > maxProposals {
		return nil, "", false
	}
	return out.Actions, out.Mood, true
}

// action is p performed by actor. The actor always comes from the server.
func (p Proposal) action(actor world.EntityID) world.Action {
	return world.Action{
		Type: world.ActionType(p.Type), Actor: actor, Place: world.PlaceID(p.PlaceID), Item: world.ItemID(p.ItemID),
		To: world.EntityID(p.To), Target: world.EntityID(p.TargetID), Delta: p.Delta, Lore: world.LoreID(p.LoreID),
		Block: p.Block, Blocks: p.Blocks,
	}
}
