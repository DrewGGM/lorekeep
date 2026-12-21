// Package trace times the stages of a turn and records one row per turn in
// the trace table of app.db, the single source of latency, token and action
// figures (architecture section 7). A trace holds identifiers and numbers
// only, never player or model text, so it is the same in every mode.
package trace

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// Stage is a timed part of a turn (architecture section 6, latency budget).
type Stage int

// The stages in turn order. TTFT is a point, not an interval: the time from
// the start of the turn to the first speech fragment. Total is the whole turn.
const (
	Guard Stage = iota
	Embed
	Retrieve
	Decide
	Engine
	TTFT
	Speak
	Total
	stageCount
)

var stageNames = [stageCount]string{"guard", "embed", "retrieve", "decide", "engine", "ttft", "speak", "total"}

// String returns the stage name that trace stats prints.
func (s Stage) String() string { return stageNames[s] }

// Span times one turn. Each stage lasts from the previous Mark to its own;
// a stage never marked took no time, because the turn does not have it yet.
type Span struct {
	turnID      string
	now         func() time.Time
	start, last time.Time
	ms          [stageCount]int64
}

// Start begins timing the turn turnID.
func Start(turnID string) *Span { return start(turnID, time.Now) }

// start takes the clock as an argument so tests can give each stage a
// known duration.
func start(turnID string, now func() time.Time) *Span {
	t := now()
	return &Span{turnID: turnID, now: now, start: t, last: t}
}

// Mark ends stage now. Marking TTFT records the time since Start and leaves
// the stage in progress untouched.
func (s *Span) Mark(stage Stage) {
	now := s.now()
	if stage == TTFT {
		s.ms[TTFT] = now.Sub(s.start).Milliseconds()
		return
	}
	s.ms[stage] = now.Sub(s.last).Milliseconds()
	s.last = now
}

// Finish returns t with the turn identifier, start time and stage durations
// of the span, Total included.
func (s *Span) Finish(t TurnTrace) TurnTrace {
	s.ms[Total] = s.now().Sub(s.start).Milliseconds()
	t.TurnID, t.Started, t.Ms = s.turnID, s.start, s.ms
	return t
}

// TurnTrace is one row of the trace table. Rejections holds the codes of
// the refused proposals; Filler marks a filler turn, which called no model.
type TurnTrace struct {
	TurnID, SessionID                          string
	Seq                                        int
	Started                                    time.Time
	Model, Arm, PromptVersion                  string
	Ms                                         [stageCount]int64
	PromptTokensDecide, CompletionTokensDecide int
	PromptTokensSpeak, CompletionTokensSpeak   int
	Proposals                                  int
	Rejections                                 []string
	Status                                     string
	Filler                                     bool
}

// Record inserts t. The retrieved memory and lore identifiers and the guard
// incidents keep their empty default until the turn produces them.
func Record(ctx context.Context, db *sql.DB, t TurnTrace) error {
	rejections := t.Rejections
	if rejections == nil {
		rejections = []string{}
	}
	// A slice of strings always encodes.
	rej, _ := json.Marshal(rejections)
	_, err := db.ExecContext(ctx, `INSERT INTO trace
		(session_id, turn_id, seq, created_at, model, arm, prompt_version,
		 t_guard_ms, t_embed_ms, t_retrieve_ms, t_decide_ms, t_engine_ms, t_ttft_ms, t_speak_ms, t_total_ms,
		 prompt_tokens_decide, prompt_tokens_speak, completion_tokens_decide, completion_tokens_speak,
		 proposals, rejections, status, filler)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.SessionID, t.TurnID, t.Seq, t.Started.Unix(), t.Model, t.Arm, t.PromptVersion,
		t.Ms[Guard], t.Ms[Embed], t.Ms[Retrieve], t.Ms[Decide], t.Ms[Engine], t.Ms[TTFT], t.Ms[Speak], t.Ms[Total],
		t.PromptTokensDecide, t.PromptTokensSpeak, t.CompletionTokensDecide, t.CompletionTokensSpeak,
		t.Proposals, string(rej), t.Status, t.Filler)
	if err != nil {
		return fmt.Errorf("record trace %s: %w", t.TurnID, err)
	}
	return nil
}
