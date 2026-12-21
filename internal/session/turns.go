package session

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
)

// Errors BeginTurn returns when a turn identifier cannot run (architecture
// section 12, idempotency contract).
var (
	// ErrTurnInProgress means another turn of the session is running.
	// BeginTurn returns it as a TurnInProgressError naming that turn.
	ErrTurnInProgress = errors.New("turn in progress")
	// ErrTurnIDConflict means the identifier was used with another body.
	ErrTurnIDConflict = errors.New("turn identifier used with another body")
)

// TurnInProgressError is ErrTurnInProgress with the turn that holds the
// session.
type TurnInProgressError struct {
	Running string
}

func (e TurnInProgressError) Error() string { return "turn " + e.Running + " in progress" }

// Is makes errors.Is(err, ErrTurnInProgress) hold.
func (e TurnInProgressError) Is(target error) bool { return target == ErrTurnInProgress }

const (
	turnRunning = "running"
	turnFailed  = "failed"
)

// BodyHash is the digest BeginTurn compares a repeated request against: the
// two fields of the turn body besides its identifier.
func BodyHash(characterID, text string) string {
	sum := sha256.Sum256([]byte(characterID + "\x00" + text))
	return hex.EncodeToString(sum[:])
}

// BeginTurn decides what a request with turnID and the body digest bodyHash
// gets, and is the session's lock: one turn runs at a time.
//
//   - nil, nil: the identifier is new and the caller holds the session until
//     it calls EndTurn.
//   - a row: the turn already ran with the same body, and its stored result
//     is the answer, so nothing runs again.
//   - ErrTurnIDConflict: the identifier came with another body.
//   - ErrTurnInProgress: another turn holds the session.
//
// A stored turn still marked running when the lock is free was cut short
// (the process stopped, or the end of the turn was never saved); it is
// marked failed, keeping the effects the engine applied (architecture
// section 12), and returned like any finished turn.
func (s *Session) BeginTurn(ctx context.Context, turnID, bodyHash string) (*TurnRow, error) {
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	if s.running != "" {
		return nil, TurnInProgressError{Running: s.running}
	}
	row, found, err := s.Turn(ctx, turnID)
	switch {
	case err != nil:
		return nil, fmt.Errorf("begin turn %s: %w", turnID, err)
	case !found:
		s.running = turnID
		return nil, nil
	case BodyHash(row.CharacterID, row.PlayerText) != bodyHash:
		return nil, ErrTurnIDConflict
	case row.Status == turnRunning:
		row.Status = turnFailed
		if err := s.Tx(ctx, func(tx *sql.Tx) error { return SaveTurn(tx, row) }); err != nil {
			return nil, fmt.Errorf("begin turn %s: %w", turnID, err)
		}
	}
	return &row, nil
}

// EndTurn releases the session after a turn BeginTurn let run.
func (s *Session) EndTurn() {
	s.turnMu.Lock()
	s.running = ""
	s.turnMu.Unlock()
}

// Turn reads the stored turn with id; the boolean is false if there is none.
func (s *Session) Turn(ctx context.Context, id string) (TurnRow, bool, error) {
	var (
		row   TurnRow
		found bool
	)
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		row, found, err = GetTurn(tx, id)
		return err
	})
	return row, found, err
}
