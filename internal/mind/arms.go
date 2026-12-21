package mind

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"lorekeep/internal/memory"
	"lorekeep/internal/session"
	"lorekeep/internal/trace"
	"lorekeep/internal/world"
)

// The memory arms of architecture section 8.
const (
	memoryNone      = "B0"
	memoryWindow    = "B1"
	memoryRelevance = "B2"
	memoryReflect   = "B4"
	memoryAll       = "B5"
	// defaultArm is the predetermined arm of architecture sections 8, 9 and
	// 11, which a session created outside eval mode runs and its traces
	// record.
	defaultArm = `{"memory":"B4","boundary":"K2","action_format":"F1"}`
)

// memoryWeights are those of the arms that rank on all three factors, B3
// and B4; B2 ranks on relevance alone.
var (
	memoryWeights    = memory.Weights{Recency: 1, Importance: 1, Relevance: 1}
	relevanceWeights = memory.Weights{Relevance: 1}
)

// MemoryLimit is how Assemble fits the memory section.
type MemoryLimit int

const (
	// MemoriesRanked keeps up to 8 within the section's 700 tokens, and
	// the budget may cut more.
	MemoriesRanked MemoryLimit = iota
	// MemoriesByTokens keeps as many as fit in the section's 700 tokens.
	MemoriesByTokens
	// MemoriesAll keeps every one, past the section's cap and the budget.
	MemoriesAll
)

// sessionArm is the part of a session's arm that mind runs on; the API
// checked the values when it created the session (T-042).
type sessionArm struct {
	Memory string `json:"memory"`
}

// armOf is the arm of sess and its JSON for the trace: the default for a
// session created without one.
func armOf(sess *session.Session) (sessionArm, string) {
	raw := sess.Arm()
	a := sessionArm{Memory: memoryReflect}
	if len(raw) == 0 || json.Unmarshal(raw, &a) != nil {
		return sessionArm{Memory: memoryReflect}, defaultArm
	}
	return a, string(raw)
}

// reflects reports whether the arm runs reflection: B4 is B3 with it, and
// B5 holds the whole stream, reflections included.
func (a sessionArm) reflects() bool { return a.Memory == memoryReflect || a.Memory == memoryAll }

// memories is what the turn's arm puts in the memory section, in the order
// the section is cut from the end, and how the section is fitted.
func (t *turn) memories(tx *sql.Tx, q []float32) ([]string, MemoryLimit, error) {
	who := t.in.CharacterID
	switch t.arm.Memory {
	case memoryNone:
		return nil, MemoriesRanked, nil
	case memoryWindow, memoryAll:
		stream, err := memory.Load(tx, who)
		if err != nil {
			return nil, 0, err
		}
		if t.arm.Memory == memoryAll {
			return texts(stream), MemoriesAll, nil
		}
		// Newest first, so the section keeps the most recent and cuts the oldest.
		stream = slices.DeleteFunc(stream, func(m memory.Memory) bool { return m.Kind != memory.KindObservation })
		slices.Reverse(stream)
		return texts(stream), MemoriesByTokens, nil
	}
	w := memoryWeights
	if t.arm.Memory == memoryRelevance {
		w = relevanceWeights
	}
	scored, err := memory.Retrieve(tx, who, q, t.state.Minute, w, maxMemories,
		memoriesCap-cost(memoriesHeader+memoriesFooter)-maxMemories*bulletTokens)
	if err != nil {
		return nil, 0, err
	}
	out := make([]string, len(scored))
	for i, m := range scored {
		out[i] = m.Text
	}
	return out, MemoriesRanked, nil
}

func texts(stream []memory.Memory) []string {
	out := make([]string, len(stream))
	for i, m := range stream {
		out[i] = m.Text
	}
	return out
}

// filler plays a filler turn (evaluation plan, section 3): the player's line
// is perceived and observed, an empty decision persisted, the given reply
// spoken and the clock advanced as in any turn, but no model is called and
// nothing is retrieved, so the memory stream is the same whatever the arm.
func (t *turn) filler(ctx context.Context) (TurnResult, error) {
	t.trace.Filler = true
	d := Decision{Applied: []Proposal{}, Rejected: []RejectedProposal{}}
	events, steps := t.apply(&d, nil)
	if err := t.commit(ctx, d, events, steps); err != nil {
		return TurnResult{}, fmt.Errorf("turn %s: persist filler: %w", t.in.TurnID, err)
	}
	speech := t.in.FillerReply
	t.span.Mark(trace.TTFT)
	t.emit(StreamEvent{Type: eventSpeechDelta, Data: speechText{Text: speech}})
	if err := t.finish(context.WithoutCancel(ctx), statusDone, speech); err != nil {
		return TurnResult{}, err
	}
	t.emit(StreamEvent{Type: eventState, Data: world.Visible(t.state, world.Player)})
	return TurnResult{Seq: t.row.Seq, Decision: d, Speech: speech}, nil
}
