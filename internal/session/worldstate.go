package session

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
)

// This file holds the only SQL that writes the world tables (FF-9). The rows
// are flat so that session stays free of world types; mind translates.

// WorldRows is the persisted world state of one session.
type WorldRows struct {
	Minute     int
	Characters []CharacterRow
	Items      []ItemRow
	Flags      []FlagRow
	Edges      []EdgeRow
	Plans      []PlanRow
}

// CharacterRow places a character, or the player, somewhere.
type CharacterRow struct {
	ID    string
	Place string
}

// ItemRow says who holds an item. HolderKind is place, character or player.
type ItemRow struct {
	ID         string
	HolderKind string
	HolderID   string
}

// FlagRow is one story flag.
type FlagRow struct {
	Key   string
	Value string
}

// EdgeRow is a typed relation. For knows edges Dst is a lore identifier;
// Label is set on kin and role edges only.
type EdgeRow struct {
	Src, Dst, Type, Label string
	Weight                int
	SinceMinute           int
}

// PlanRow is one block of a character's day.
type PlanRow struct {
	CharacterID string
	Day         int
	StartMinute int
	EndMinute   int
	Place       string
	Activity    string
	Source      string
}

// EventRow is one world event as stored; Payload is a JSON object.
type EventRow struct {
	Minute  int
	Type    string
	Actor   string
	Place   string
	Payload string
}

// TurnRow is one turn as stored; Decision is JSON.
type TurnRow struct {
	ID          string
	Seq         int
	CharacterID string
	PlayerText  string
	Status      string
	Decision    string
	Speech      string
	CreatedAt   int64
}

// SaveWorld writes rows into the world tables. The engine never removes a
// character, item, flag or edge, so those rows are upserted, which keeps the
// mood column and the minute an edge first appeared. Plan blocks are
// replaced because a replan drops blocks.
func SaveWorld(tx *sql.Tx, rows WorldRows) error {
	stmts := []struct {
		query string
		args  [][]any
	}{
		{`INSERT INTO clock (id, game_minute) VALUES (1, ?)
			ON CONFLICT (id) DO UPDATE SET game_minute = excluded.game_minute`,
			[][]any{{rows.Minute}}},
		{`INSERT INTO character_state (character_id, place_id) VALUES (?, ?)
			ON CONFLICT (character_id) DO UPDATE SET place_id = excluded.place_id`,
			argsOf(rows.Characters, func(r CharacterRow) []any { return []any{r.ID, r.Place} })},
		{`INSERT INTO item_state (item_id, holder_kind, holder_id) VALUES (?, ?, ?)
			ON CONFLICT (item_id) DO UPDATE SET holder_kind = excluded.holder_kind, holder_id = excluded.holder_id`,
			argsOf(rows.Items, func(r ItemRow) []any { return []any{r.ID, r.HolderKind, r.HolderID} })},
		{`INSERT INTO flag (key, value) VALUES (?, ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
			argsOf(rows.Flags, func(r FlagRow) []any { return []any{r.Key, r.Value} })},
		{`INSERT INTO edge (src, dst, type, label, weight, since_minute) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (src, dst, type) DO UPDATE SET weight = excluded.weight, label = excluded.label`,
			argsOf(rows.Edges, func(r EdgeRow) []any { return []any{r.Src, r.Dst, r.Type, r.Label, r.Weight, r.SinceMinute} })},
		{`DELETE FROM plan_block`, [][]any{{}}},
		{`INSERT INTO plan_block (character_id, day, start_minute, end_minute, place_id, activity, source)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			argsOf(rows.Plans, func(r PlanRow) []any {
				return []any{r.CharacterID, r.Day, r.StartMinute, r.EndMinute, r.Place, r.Activity, r.Source}
			})},
	}
	for _, st := range stmts {
		if err := execEach(tx, st.query, st.args); err != nil {
			return fmt.Errorf("save world: %w", err)
		}
	}
	return nil
}

// LoadWorld reads the world tables in a stable order. It fails if the world
// was never saved.
func LoadWorld(tx *sql.Tx) (WorldRows, error) {
	var rows WorldRows
	if err := tx.QueryRow(`SELECT game_minute FROM clock WHERE id = 1`).Scan(&rows.Minute); err != nil {
		return WorldRows{}, fmt.Errorf("load world: clock: %w", err)
	}
	var charErr, itemErr, flagErr, edgeErr, planErr error
	rows.Characters, charErr = queryRows(tx, `SELECT character_id, place_id FROM character_state ORDER BY character_id`,
		func(r *CharacterRow) []any { return []any{&r.ID, &r.Place} })
	rows.Items, itemErr = queryRows(tx, `SELECT item_id, holder_kind, holder_id FROM item_state ORDER BY item_id`,
		func(r *ItemRow) []any { return []any{&r.ID, &r.HolderKind, &r.HolderID} })
	rows.Flags, flagErr = queryRows(tx, `SELECT key, value FROM flag ORDER BY key`,
		func(r *FlagRow) []any { return []any{&r.Key, &r.Value} })
	rows.Edges, edgeErr = queryRows(tx, `SELECT src, dst, type, label, weight, since_minute FROM edge ORDER BY src, dst, type`,
		func(r *EdgeRow) []any { return []any{&r.Src, &r.Dst, &r.Type, &r.Label, &r.Weight, &r.SinceMinute} })
	rows.Plans, planErr = queryRows(tx, `SELECT character_id, day, start_minute, end_minute, place_id, activity, source
		FROM plan_block ORDER BY character_id, day, start_minute`,
		func(r *PlanRow) []any {
			return []any{&r.CharacterID, &r.Day, &r.StartMinute, &r.EndMinute, &r.Place, &r.Activity, &r.Source}
		})
	if err := errors.Join(charErr, itemErr, flagErr, edgeErr, planErr); err != nil {
		return WorldRows{}, fmt.Errorf("load world: %w", err)
	}
	return rows, nil
}

// AppendEvents inserts the events of one turn. world_event is insert-only.
func AppendEvents(tx *sql.Tx, turnID string, events []EventRow) error {
	args := make([][]any, len(events))
	for i, e := range events {
		args[i] = []any{e.Minute, e.Type, e.Actor, e.Place, e.Payload, turnID}
	}
	err := execEach(tx, `INSERT INTO world_event (game_minute, type, actor_id, place_id, payload, turn_id)
		VALUES (?, ?, ?, ?, ?, ?)`, args)
	if err != nil {
		return fmt.Errorf("append events of turn %s: %w", turnID, err)
	}
	return nil
}

// SaveTurn inserts a turn or, if it exists, updates the fields a running turn
// fills in as it finishes.
func SaveTurn(tx *sql.Tx, t TurnRow) error {
	_, err := tx.Exec(`INSERT INTO turn (id, seq, character_id, player_text, status, decision, speech, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET status = excluded.status, decision = excluded.decision, speech = excluded.speech`,
		t.ID, t.Seq, t.CharacterID, t.PlayerText, t.Status, t.Decision, t.Speech, t.CreatedAt)
	if err != nil {
		return fmt.Errorf("save turn %s: %w", t.ID, err)
	}
	return nil
}

// NextTurnSeq returns the sequence number the next turn of the session takes.
func NextTurnSeq(tx *sql.Tx) (int, error) {
	var seq int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(seq), 0) + 1 FROM turn`).Scan(&seq); err != nil {
		return 0, fmt.Errorf("next turn seq: %w", err)
	}
	return seq, nil
}

// GetTurn returns the turn with id; the boolean is false if there is none.
func GetTurn(tx *sql.Tx, id string) (TurnRow, bool, error) {
	var t TurnRow
	err := tx.QueryRow(`SELECT id, seq, character_id, player_text, status, decision, speech, created_at
		FROM turn WHERE id = ?`, id).
		Scan(&t.ID, &t.Seq, &t.CharacterID, &t.PlayerText, &t.Status, &t.Decision, &t.Speech, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return TurnRow{}, false, nil
	}
	if err != nil {
		return TurnRow{}, false, fmt.Errorf("get turn %s: %w", id, err)
	}
	return t, true, nil
}

// RecentTurns returns the last n turns with characterID that ended with
// speech, done or cut to a fallback line, oldest first: the dialogue window
// of architecture section 6.
func RecentTurns(tx *sql.Tx, characterID string, n int) ([]TurnRow, error) {
	out, err := queryRows(tx, `SELECT id, seq, character_id, player_text, status, decision, speech, created_at
		FROM turn WHERE character_id = ? AND status IN ('done', 'timeout') AND speech <> ''
		ORDER BY seq DESC LIMIT ?`, func(t *TurnRow) []any {
		return []any{&t.ID, &t.Seq, &t.CharacterID, &t.PlayerText, &t.Status, &t.Decision, &t.Speech, &t.CreatedAt}
	}, characterID, n)
	if err != nil {
		return nil, fmt.Errorf("recent turns with %s: %w", characterID, err)
	}
	slices.Reverse(out)
	return out, nil
}

func execEach(tx *sql.Tx, query string, args [][]any) error {
	if len(args) == 0 {
		return nil
	}
	stmt, err := tx.Prepare(query)
	if err != nil {
		return err
	}
	for _, a := range args {
		if _, err := stmt.Exec(a...); err != nil {
			return errors.Join(err, stmt.Close())
		}
	}
	return stmt.Close()
}

// queryRows scans every row of query with args into a T; fields returns the
// addresses to scan into.
func queryRows[T any](tx *sql.Tx, query string, fields func(*T) []any, args ...any) ([]T, error) {
	rs, err := tx.Query(query, args...)
	if err != nil {
		return nil, err
	}
	var out []T
	for rs.Next() {
		var row T
		if err := rs.Scan(fields(&row)...); err != nil {
			return nil, errors.Join(err, rs.Close())
		}
		out = append(out, row)
	}
	return out, errors.Join(rs.Err(), rs.Close())
}

func argsOf[T any](rows []T, args func(T) []any) [][]any {
	out := make([][]any, len(rows))
	for i, r := range rows {
		out[i] = args(r)
	}
	return out
}

// ActionRow is the stored reply to a player action: the HTTP status and the
// JSON body sent, under the action's Idempotency-Key.
type ActionRow struct {
	Key, BodyHash string
	Status        int
	Response      string
}

// SaveAction stores the reply to a player action. A key is stored once.
func SaveAction(tx *sql.Tx, a ActionRow) error {
	_, err := tx.Exec(`INSERT INTO player_action (key, body_hash, status, response) VALUES (?, ?, ?, ?)`,
		a.Key, a.BodyHash, a.Status, a.Response)
	if err != nil {
		return fmt.Errorf("save action %s: %w", a.Key, err)
	}
	return nil
}

// GetAction reads the stored reply to the action with key; the boolean is
// false if there is none.
func GetAction(tx *sql.Tx, key string) (ActionRow, bool, error) {
	a := ActionRow{Key: key}
	err := tx.QueryRow(`SELECT body_hash, status, response FROM player_action WHERE key = ?`, key).
		Scan(&a.BodyHash, &a.Status, &a.Response)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ActionRow{}, false, nil
	case err != nil:
		return ActionRow{}, false, fmt.Errorf("get action %s: %w", key, err)
	}
	return a, true, nil
}
