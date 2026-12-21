package mind

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"lorekeep/internal/session"
	"lorekeep/internal/trace"
	"lorekeep/internal/world"
)

// defaultFallback is said by a character whose card has no fallback lines.
const defaultFallback = "Give me a moment."

// fallbackLine is what c says when its decision does not arrive in time
// (FR-24): one of the card's fallback lines, picked from the session seed
// and the turn number, so a replay of the session picks the same one.
func fallbackLine(c world.Character, seed int64, seq int) string {
	n := int64(len(c.Fallbacks))
	if n == 0 {
		return defaultFallback
	}
	return c.Fallbacks[((seed+int64(seq))%n+n)%n]
}

// fallback ends a turn whose decision timed out (AC-10): nothing is applied,
// the clock stands still and the character says a fallback line. The turn
// is stored and traced as timeout, and the stream still runs decision,
// speech, state, so the client needs no other path.
func (t *turn) fallback(ctx context.Context) (TurnResult, error) {
	who := t.world.Characters[world.EntityID(t.in.CharacterID)]
	line := fallbackLine(who, t.sess.Seed(), t.row.Seq)
	d := Decision{Applied: []Proposal{}, Rejected: []RejectedProposal{}}
	// Two empty lists always marshal.
	raw, _ := json.Marshal(d)
	t.row.Status, t.row.Speech, t.row.Decision = statusTimeout, line, string(raw)
	t.trace.Status = statusTimeout
	err := t.sess.Tx(ctx, func(tx *sql.Tx) error { return session.SaveTurn(tx, t.row) })
	if err != nil {
		return TurnResult{}, fmt.Errorf("turn %s: save timeout: %w", t.in.TurnID, err)
	}
	t.emit(StreamEvent{Type: eventDecision, Data: d})
	t.span.Mark(trace.TTFT)
	t.emit(StreamEvent{Type: eventSpeechDelta, Data: speechText{Text: line}})
	t.emit(StreamEvent{Type: eventState, Data: world.Visible(t.state, world.Player)})
	return TurnResult{Seq: t.row.Seq, Decision: d, Speech: line}, nil
}
