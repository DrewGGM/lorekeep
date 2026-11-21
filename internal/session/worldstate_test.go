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
