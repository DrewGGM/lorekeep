package session_test

import (
	"context"
	"database/sql"
	"testing"

	"lorekeep/internal/session"
)

func TestSaveTurnUpdatesARunningTurn(t *testing.T) {
	sess, _ := create(t, openStore(t, t.TempDir()))
	running := session.TurnRow{ID: "t1", Seq: 1, CharacterID: "maren", PlayerText: "hello", Status: "running", Decision: "{}", CreatedAt: 9}
	done := running
	done.Status, done.Decision, done.Speech = "done", `{"actions":[]}`, "Mind the cord."
	var got session.TurnRow
	var found bool
	err := sess.Tx(context.Background(), func(tx *sql.Tx) error {
		if err := session.SaveTurn(tx, running); err != nil {
			return err
		}
		if err := session.SaveTurn(tx, done); err != nil {
			return err
		}
		var err error
		got, found, err = session.GetTurn(tx, "t1")
		return err
	})
	if err != nil {
		t.Fatalf("Tx: %v", err)
	}
	if !found || got != done {
		t.Errorf("GetTurn = %+v, %v; want %+v, true", got, found, done)
	}
}

func TestGetTurnReportsAMissingTurn(t *testing.T) {
	sess, _ := create(t, openStore(t, t.TempDir()))
	err := sess.Tx(context.Background(), func(tx *sql.Tx) error {
		_, found, err := session.GetTurn(tx, "absent")
		if found {
			t.Error("GetTurn(absent) found a turn")
		}
		return err
	})
	if err != nil {
		t.Fatalf("Tx: %v", err)
	}
}

// The window holds the last turns with that character that ended with
// speech, oldest first.
func TestRecentTurnsIsTheDialogueWindow(t *testing.T) {
	sess, _ := create(t, openStore(t, t.TempDir()))
	turns := []session.TurnRow{
		{ID: "t1", Seq: 1, CharacterID: "nell", Status: "done", Speech: "One."},
		{ID: "t2", Seq: 2, CharacterID: "maren", Status: "done", Speech: "Other character."},
		{ID: "t3", Seq: 3, CharacterID: "nell", Status: "failed", Speech: "Cut."},
		{ID: "t4", Seq: 4, CharacterID: "nell", Status: "timeout", Speech: "Give me a moment."},
		{ID: "t5", Seq: 5, CharacterID: "nell", Status: "done", Speech: "Five."},
		{ID: "t6", Seq: 6, CharacterID: "nell", Status: "running"},
	}
	var got []session.TurnRow
	err := sess.Tx(context.Background(), func(tx *sql.Tx) error {
		for _, tr := range turns {
			tr.Decision = "{}"
			if err := session.SaveTurn(tx, tr); err != nil {
				return err
			}
		}
		var err error
		got, err = session.RecentTurns(tx, "nell", 2)
		return err
	})
	if err != nil {
		t.Fatalf("Tx: %v", err)
	}
	if len(got) != 2 || got[0].ID != "t4" || got[1].ID != "t5" {
		t.Errorf("RecentTurns = %+v, want t4 then t5", got)
	}
}
