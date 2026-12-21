package memory_test

import (
	"context"
	"database/sql"
	"reflect"
	"strings"
	"testing"

	"lorekeep/internal/memory"
	"lorekeep/internal/session"
)

func TestImportanceFor(t *testing.T) {
	tests := []struct {
		name     string
		kind     memory.ObservationKind
		mentions bool
		want     int
	}{
		{name: "arrival or departure", kind: memory.ObsMovement, want: 2},
		{name: "own proposal rejected", kind: memory.ObsOwnRejected, want: 2},
		{name: "line heard, addressed to another", kind: memory.ObsOverheard, want: 3},
		{name: "line addressed to me", kind: memory.ObsAddressed, want: 4},
		{name: "rumour received", kind: memory.ObsRumor, want: 5},
		{name: "trust adjusted by 5 or more", kind: memory.ObsTrustAdjusted, want: 6},
		{name: "lore fact shared or received", kind: memory.ObsFactShared, want: 6},
		{name: "item given or received", kind: memory.ObsItem, want: 7},
		{name: "commitment made or broken", kind: memory.ObsCommitment, want: 7},
		{name: "own reflection", kind: memory.ObsReflection, want: 8},
		{name: "line addressed to me naming an entity by alias", kind: memory.ObsAddressed, mentions: true, want: 5},
		{name: "overheard line naming an entity earns nothing", kind: memory.ObsOverheard, mentions: true, want: 3},
		{name: "item event naming an entity earns nothing", kind: memory.ObsItem, mentions: true, want: 7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := memory.ImportanceFor(tt.kind, tt.mentions); got != tt.want {
				t.Errorf("ImportanceFor = %d, want %d", got, tt.want)
			}
		})
	}
}

// openTx runs fn in a transaction of a fresh session database.
func openTx(t *testing.T, fn func(tx *sql.Tx)) {
	t.Helper()
	st, err := session.OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	sess, _, err := st.Create(context.Background(), session.CreateOpts{Mode: "local", WorldHash: "w"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	err = sess.Tx(context.Background(), func(tx *sql.Tx) error {
		// t.Fatalf in fn exits the goroutine without returning, so Tx would
		// leave the transaction open and the database file busy.
		done := false
		defer func() {
			if !done {
				_ = tx.Rollback()
			}
		}()
		fn(tx)
		done = true
		return nil
	})
	if err != nil {
		t.Fatalf("Tx: %v", err)
	}
}

func TestAppendThenLoad(t *testing.T) {
	openTx(t, func(tx *sql.Tx) {
		event := insertEvent(t, tx)
		first := memory.Memory{Owner: "maren", Kind: memory.KindObservation, Text: "The traveller arrived.", Importance: 2,
			CreatedMinute: 720, LastAccessMinute: 720, SourceEventID: event}
		second := memory.Memory{Owner: "maren", Kind: memory.KindReflection, Text: "The traveller is curious.", Importance: 8,
			CreatedMinute: 730, LastAccessMinute: 730, Embedding: []float32{0.25, -1, 3.5}, Reflected: true}
		other := memory.Memory{Owner: "nell", Kind: memory.KindObservation, Text: "Someone left.", Importance: 2, CreatedMinute: 720, LastAccessMinute: 720}
		for _, m := range []*memory.Memory{&first, &second, &other} {
			id, err := memory.Append(tx, *m)
			if err != nil {
				t.Fatalf("Append(%q): %v", m.Text, err)
			}
			m.ID = id
		}
		got, err := memory.Load(tx, "maren")
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if want := []memory.Memory{first, second}; !reflect.DeepEqual(got, want) {
			t.Errorf("Load = %+v\nwant %+v", got, want)
		}
	})
}

func TestAppendRejectsWhatTheSchemaForbids(t *testing.T) {
	ok := memory.Memory{Owner: "maren", Kind: memory.KindObservation, Text: "x", Importance: 2}
	tests := []struct {
		name   string
		change func(m *memory.Memory)
		want   string // part of the error; empty for a memory the schema accepts
	}{
		{name: "valid", change: func(*memory.Memory) {}},
		{name: "importance 0", change: func(m *memory.Memory) { m.Importance = 0 }, want: "CHECK constraint failed"},
		{name: "importance 11", change: func(m *memory.Memory) { m.Importance = 11 }, want: "CHECK constraint failed"},
		{name: "unknown kind", change: func(m *memory.Memory) { m.Kind = "dream" }, want: "CHECK constraint failed"},
		{name: "unknown source event", change: func(m *memory.Memory) { m.SourceEventID = 999 }, want: "FOREIGN KEY constraint failed"},
		{name: "empty embedding", change: func(m *memory.Memory) { m.Embedding = []float32{} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			openTx(t, func(tx *sql.Tx) {
				m := ok
				tt.change(&m)
				_, err := memory.Append(tx, m)
				if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
					t.Errorf("Append error = %v, want %q", err, tt.want)
				}
			})
		})
	}
}

func TestEmbeddingNullUntilComputed(t *testing.T) {
	openTx(t, func(tx *sql.Tx) {
		id, err := memory.Append(tx, memory.Memory{Owner: "maren", Kind: memory.KindObservation, Text: "x", Importance: 2, Embedding: []float32{}})
		if err != nil {
			t.Fatalf("Append: %v", err)
		}
		var null bool
		if err := tx.QueryRow(`SELECT embedding IS NULL FROM memory WHERE id = ?`, id).Scan(&null); err != nil || !null {
			t.Errorf("embedding IS NULL = %v (%v), want an empty vector stored as NULL", null, err)
		}
		if _, err := tx.Exec(`UPDATE memory SET embedding = x'000000' WHERE id = ?`, id); err == nil || !strings.Contains(err.Error(), "CHECK constraint failed") {
			t.Error("a blob that is not a whole number of float32s was stored")
		}
	})
}

func appendOne(t *testing.T, tx *sql.Tx) int64 {
	t.Helper()
	id, err := memory.Append(tx, memory.Memory{Owner: "maren", Kind: memory.KindObservation, Text: "x", Importance: 2})
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	return id
}

// The next two tests are architecture §7: a memory changes only in
// last_access_minute, embedding and reflected, and is never deleted.

func TestMemoryAllowsItsMutableColumns(t *testing.T) {
	openTx(t, func(tx *sql.Tx) {
		id := appendOne(t, tx)
		for _, update := range []string{
			`UPDATE memory SET last_access_minute = 800 WHERE id = ?`,
			`UPDATE memory SET embedding = x'0000803f' WHERE id = ?`,
			`UPDATE memory SET reflected = 1 WHERE id = ?`,
		} {
			if _, err := tx.Exec(update, id); err != nil {
				t.Errorf("%s: %v", update, err)
			}
		}
		got, err := memory.Load(tx, "maren")
		if err != nil || len(got) != 1 || got[0].LastAccessMinute != 800 || !got[0].Reflected ||
			!reflect.DeepEqual(got[0].Embedding, []float32{1}) {
			t.Errorf("after the allowed updates Load = %+v (%v), want minute 800, embedding [1], reflected", got, err)
		}
	})
}

func TestMemoryRefusesChangesToFixedColumns(t *testing.T) {
	openTx(t, func(tx *sql.Tx) {
		id := appendOne(t, tx)
		refused := map[string]string{
			`UPDATE memory SET text = 'y' WHERE id = ?`:             "only last_access_minute",
			`UPDATE memory SET importance = 9 WHERE id = ?`:         "only last_access_minute",
			`UPDATE memory SET owner_id = 'nell' WHERE id = ?`:      "only last_access_minute",
			`UPDATE memory SET kind = 'plan' WHERE id = ?`:          "only last_access_minute",
			`UPDATE memory SET created_minute = 1 WHERE id = ?`:     "only last_access_minute",
			`UPDATE memory SET source_event_id = NULL WHERE id = ?`: "only last_access_minute",
			`UPDATE memory SET id = 99 WHERE id = ?`:                "only last_access_minute",
			`DELETE FROM memory WHERE id = ?`:                       "never deleted",
		}
		for stmt, want := range refused {
			if _, err := tx.Exec(stmt, id); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error %v, want %q", stmt, err, want)
			}
		}
	})
}

func TestEvidenceLinksMemories(t *testing.T) {
	openTx(t, func(tx *sql.Tx) {
		seen, err := memory.Append(tx, memory.Memory{Owner: "maren", Kind: memory.KindObservation, Text: "x", Importance: 2})
		if err != nil {
			t.Fatalf("Append: %v", err)
		}
		belief, err := memory.Append(tx, memory.Memory{Owner: "maren", Kind: memory.KindReflection, Text: "y", Importance: 8})
		if err != nil {
			t.Fatalf("Append: %v", err)
		}
		if _, err := tx.Exec(`INSERT INTO memory_evidence (reflection_id, evidence_id) VALUES (?, ?)`, belief, seen); err != nil {
			t.Errorf("evidence between two memories: %v", err)
		}
		for bad, want := range map[[2]int64]string{
			{belief, 999}:    "FOREIGN KEY constraint failed",
			{999, seen}:      "FOREIGN KEY constraint failed",
			{belief, belief}: "CHECK constraint failed",
		} {
			if _, err := tx.Exec(`INSERT INTO memory_evidence (reflection_id, evidence_id) VALUES (?, ?)`, bad[0], bad[1]); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("evidence %v: error %v, want %q", bad, err, want)
			}
		}
	})
}

func insertEvent(t *testing.T, tx *sql.Tx) int64 {
	t.Helper()
	res, err := tx.Exec(`INSERT INTO world_event (game_minute, type, actor_id, place_id, turn_id) VALUES (720, 'arrived', 'player', 'relay_hall', 't')`)
	if err != nil {
		t.Fatalf("insert event: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}
