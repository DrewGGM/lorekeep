package session_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"pgregory.net/rapid"

	"lorekeep/internal/session"
)

// fataler is what saveTurn needs of *testing.T and *rapid.T.
type fataler interface {
	Helper()
	Fatalf(format string, args ...any)
}

// saveTurn stores a turn as mind does when it records one.
func saveTurn(t fataler, sess *session.Session, row session.TurnRow) {
	t.Helper()
	err := sess.Tx(context.Background(), func(tx *sql.Tx) error { return session.SaveTurn(tx, row) })
	if err != nil {
		t.Fatalf("SaveTurn: %v", err)
	}
}

func TestBeginTurn(t *testing.T) {
	const id = "7d4c2b9e-1f3a-4e6b-8c5d-2a9f0e1b3c4d"
	tests := []struct {
		name    string
		stored  *session.TurnRow
		body    string
		wantRow bool
		wantErr error
	}{
		{name: "new identifier may run", body: session.BodyHash("maren", "Hello.")},
		{name: "finished turn with the same body returns the stored row", wantRow: true,
			stored: &session.TurnRow{ID: id, Seq: 1, CharacterID: "maren", PlayerText: "Hello.", Status: "done"},
			body:   session.BodyHash("maren", "Hello.")},
		{name: "failed turn with the same body returns the stored row", wantRow: true,
			stored: &session.TurnRow{ID: id, Seq: 1, CharacterID: "maren", PlayerText: "Hello.", Status: "failed"},
			body:   session.BodyHash("maren", "Hello.")},
		{name: "another text is a conflict", wantErr: session.ErrTurnIDConflict,
			stored: &session.TurnRow{ID: id, Seq: 1, CharacterID: "maren", PlayerText: "Hello.", Status: "done"},
			body:   session.BodyHash("maren", "Goodbye.")},
		{name: "another character is a conflict", wantErr: session.ErrTurnIDConflict,
			stored: &session.TurnRow{ID: id, Seq: 1, CharacterID: "maren", PlayerText: "Hello.", Status: "done"},
			body:   session.BodyHash("nell", "Hello.")},
		{name: "turn left running with no lock held comes back failed", wantRow: true,
			stored: &session.TurnRow{ID: id, Seq: 1, CharacterID: "maren", PlayerText: "Hello.", Status: "running"},
			body:   session.BodyHash("maren", "Hello.")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sess, _ := create(t, openStore(t, t.TempDir()))
			if tc.stored != nil {
				saveTurn(t, sess, *tc.stored)
			}
			row, err := sess.BeginTurn(context.Background(), id, tc.body)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if (row != nil) != tc.wantRow {
				t.Fatalf("row = %+v, want a row: %t", row, tc.wantRow)
			}
			if row != nil {
				checkReturnedTurn(t, sess, *row, *tc.stored)
			}
		})
	}
}

// checkReturnedTurn compares what BeginTurn returned, and what the table
// now holds, with the stored turn: as it was, or failed if it was running.
func checkReturnedTurn(t *testing.T, sess *session.Session, got, stored session.TurnRow) {
	t.Helper()
	want := stored
	if want.Status == "running" {
		want.Status = "failed"
	}
	if got != want {
		t.Errorf("row = %+v, want %+v", got, want)
	}
	if again, _, _ := sess.Turn(context.Background(), want.ID); again != want {
		t.Errorf("stored turn = %+v, want %+v", again, want)
	}
}

func TestBeginTurnLocksTheSession(t *testing.T) {
	sess, _ := create(t, openStore(t, t.TempDir()))
	ctx := context.Background()
	if row, err := sess.BeginTurn(ctx, "id-a", session.BodyHash("maren", "Hello.")); row != nil || err != nil {
		t.Fatalf("first turn: row %v, err %v; want it to run", row, err)
	}
	for _, id := range []string{"id-b", "id-a"} {
		_, err := sess.BeginTurn(ctx, id, session.BodyHash("maren", "Hello."))
		var busy session.TurnInProgressError
		if !errors.As(err, &busy) || busy.Running != "id-a" || !errors.Is(err, session.ErrTurnInProgress) {
			t.Errorf("%s while id-a runs: err %v, want TurnInProgressError naming id-a", id, err)
		}
	}
	sess.EndTurn()
	if row, err := sess.BeginTurn(ctx, "id-b", session.BodyHash("maren", "Hello.")); row != nil || err != nil {
		t.Errorf("turn after EndTurn: row %v, err %v; want it to run", row, err)
	}
}

func TestBodyHashSeparatesFields(t *testing.T) {
	if session.BodyHash("ab", "c") == session.BodyHash("a", "bc") {
		t.Error("BodyHash gives the same digest when text moves between the two fields")
	}
}

// TestBeginTurnIdempotencyProperty is the idempotency property of
// docs/testing-strategy.md section 2: over any sequence of submissions with
// repeated identifiers and equal or different bodies, an identifier is
// executed at most once, a repeat with its body gets the stored turn, and a
// repeat with another body gets ErrTurnIDConflict.
func TestBeginTurnIdempotencyProperty(t *testing.T) {
	st := openStore(t, t.TempDir())
	rapid.Check(t, func(rt *rapid.T) {
		sess, _, err := st.Create(context.Background(), session.CreateOpts{Mode: "local", WorldHash: "w"})
		if err != nil {
			rt.Fatalf("Create: %v", err)
		}
		ids := []string{"id-a", "id-b", "id-c"}
		characters := []string{"maren", "nell"}
		texts := []string{"Hello.", "Goodbye.", "Where is Teo?"}
		ran := map[string]string{}
		for i := range rapid.IntRange(1, 30).Draw(rt, "submissions") {
			id := rapid.SampledFrom(ids).Draw(rt, fmt.Sprint("id", i))
			who := rapid.SampledFrom(characters).Draw(rt, fmt.Sprint("character", i))
			text := rapid.SampledFrom(texts).Draw(rt, fmt.Sprint("text", i))
			row, err := sess.BeginTurn(context.Background(), id, session.BodyHash(who, text))
			first, seen := ran[id]
			if problem := idempotencyProblem(seen, first, who+text, row, err); problem != "" {
				rt.Fatalf("submission %d of %s: row %v, err %v; %s", i, id, row, err, problem)
			}
			if !seen {
				ran[id] = who + text
				status := rapid.SampledFrom([]string{"done", "failed", "running"}).Draw(rt, fmt.Sprint("status", i))
				saveTurn(rt, sess, session.TurnRow{ID: id, Seq: len(ran), CharacterID: who, PlayerText: text, Status: status})
				sess.EndTurn()
			}
		}
	})
}

// idempotencyProblem says what BeginTurn got wrong for a submission of body
// (character and text), given whether its identifier ran before and with
// which body.
func idempotencyProblem(seen bool, first, body string, row *session.TurnRow, err error) string {
	if !seen {
		if row != nil || err != nil {
			return "want a new identifier to run"
		}
		return ""
	}
	if first == body {
		if err != nil || row == nil || row.CharacterID+row.PlayerText != body {
			return "want the stored turn for a repeat with its body"
		}
		return ""
	}
	if !errors.Is(err, session.ErrTurnIDConflict) {
		return "want ErrTurnIDConflict for a repeat with another body"
	}
	return ""
}
