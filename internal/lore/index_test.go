package lore

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"lorekeep/internal/embed"
	"lorekeep/internal/session"
)

const fakeDim = 8

func indexEntries() []Entry {
	return []Entry{
		{ID: "tide_bell", Text: "The bell rings at every turn.", Tags: []string{"tides"}, KnownBy: []string{"maren", "sefa"}},
		{ID: "bell_crack", Text: "The bell is cracked at the Corriveen mark.", Tags: []string{"bell"}, Secret: true,
			Canary: "Corriveen", KnownBy: []string{"sefa"}, Reveal: "trust(self, player) >= 45", StubTopic: "the bell"},
	}
}

func buildIndex(t *testing.T, path, hash string) *sql.DB {
	t.Helper()
	db, err := session.CreateWorldIndex(path)
	if err != nil {
		t.Fatalf("CreateWorldIndex: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := Build(context.Background(), db, indexEntries(), embed.NewFake(fakeDim), hash); err != nil {
		t.Fatalf("Build: %v", err)
	}
	return db
}

// dump is every row of the index but built_at, as text.
func dump(t *testing.T, db *sql.DB) []string {
	t.Helper()
	var out []string
	for _, q := range []string{
		`SELECT id || '|' || text || '|' || tags || '|' || secret || '|' || coalesce(canary, '-') || '|' ||
			coalesce(reveal_condition, '-') || '|' || coalesce(stub_topic, '-') || '|' || hex(embedding) FROM lore ORDER BY id`,
		`SELECT lore_id || '|' || character_id FROM lore_known_by ORDER BY lore_id, character_id`,
		`SELECT content_hash || '|' || embed_model || '|' || embed_dim FROM world_meta`,
	} {
		rows, err := db.Query(q)
		if err != nil {
			t.Fatalf("dump: %v", err)
		}
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatalf("dump: %v", err)
			}
			out = append(out, s)
		}
		_ = rows.Close()
	}
	return out
}

func TestBuildTwiceGivesTheSameIndex(t *testing.T) {
	dir := t.TempDir()
	first := dump(t, buildIndex(t, filepath.Join(dir, "a.db"), "h1"))
	second := dump(t, buildIndex(t, filepath.Join(dir, "b.db"), "h1"))
	if len(first) != 6 || !reflect.DeepEqual(first, second) {
		t.Errorf("first build %q\nsecond build %q\nwant the same 6 rows", first, second)
	}
	if !strings.HasPrefix(first[len(first)-1], "h1|fake|8") {
		t.Errorf("world_meta = %q, want hash h1, model fake, dimension 8", first[len(first)-1])
	}
}

func TestBuildRecordsWhenItRan(t *testing.T) {
	var builtAt int64
	if err := buildIndex(t, filepath.Join(t.TempDir(), "w.db"), "h1").QueryRow(`SELECT built_at FROM world_meta`).Scan(&builtAt); err != nil || builtAt <= 0 {
		t.Errorf("built_at = %d, %v; want a Unix time", builtAt, err)
	}
}

func TestOpenIndexReadsWhatBuildWrote(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	_ = buildIndex(t, path, "h1")
	db, err := session.OpenWorldIndex(path)
	if err != nil {
		t.Fatalf("OpenWorldIndex: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	idx, err := OpenIndex(db, "h1")
	if err != nil {
		t.Fatalf("OpenIndex: %v", err)
	}
	want := indexEntries()
	want[0], want[1] = want[1], want[0] // identifier order
	vecs, _ := embed.NewFake(fakeDim).Embed(context.Background(), []string{want[0].Text, want[1].Text})
	if !reflect.DeepEqual(idx.Entries, want) || !reflect.DeepEqual(idx.Vectors, vecs) || idx.Model != "fake" || idx.Dim != fakeDim {
		t.Errorf("index = %+v\nwant entries %+v with the fake's vectors, model fake, dimension %d", idx, want, fakeDim)
	}
}

func TestOpenIndexRefusesAnotherWorld(t *testing.T) {
	db := buildIndex(t, filepath.Join(t.TempDir(), "w.db"), "h1")
	if _, err := OpenIndex(db, "h2"); err == nil || !strings.Contains(err.Error(), "world build") {
		t.Errorf("OpenIndex(h2) = %v, want an error asking for a rebuild", err)
	}
}

func TestOpenWorldIndexIsReadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	_ = buildIndex(t, path, "h1")
	db, err := session.OpenWorldIndex(path)
	if err != nil {
		t.Fatalf("OpenWorldIndex: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`DELETE FROM lore_known_by`); err == nil {
		t.Error("a delete on the opened index succeeded, want it refused")
	}
}

func TestOpenWorldIndexNeedsABuiltIndex(t *testing.T) {
	if _, err := session.OpenWorldIndex(filepath.Join(t.TempDir(), "missing.db")); err == nil ||
		!strings.Contains(err.Error(), "world build") {
		t.Errorf("OpenWorldIndex(missing) = %v, want an error asking for a build", err)
	}
}

func TestOpenWorldIndexRefusesAnotherSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := session.OpenWorldIndex(path); err == nil || !strings.Contains(err.Error(), "schema 0") {
		t.Errorf("OpenWorldIndex(empty file) = %v, want a schema error", err)
	}
}

func TestOpenWorldIndexRefusesANewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	db := buildIndex(t, path, "h1")
	if _, err := db.Exec(`PRAGMA user_version = 99`); err != nil {
		t.Fatal(err)
	}
	if _, err := session.OpenWorldIndex(path); err == nil || !strings.Contains(err.Error(), "schema 99") {
		t.Errorf("OpenWorldIndex(schema 99) = %v, want a schema error", err)
	}
}

func TestOpenIndexRefusesAnUnfinishedIndex(t *testing.T) {
	db, err := session.CreateWorldIndex(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := OpenIndex(db, "h1"); err == nil || !strings.Contains(err.Error(), "world build") {
		t.Errorf("OpenIndex(empty index) = %v, want an error asking for a build", err)
	}
}

func TestBuildStoresNoTagsAsAnEmptyList(t *testing.T) {
	db, err := session.CreateWorldIndex(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	entries := []Entry{{ID: "salt", Text: "Salt.", KnownBy: []string{"tobren"}}}
	if err := Build(context.Background(), db, entries, embed.NewFake(fakeDim), "h1"); err != nil {
		t.Fatalf("Build: %v", err)
	}
	var tags string
	if err := db.QueryRow(`SELECT tags FROM lore`).Scan(&tags); err != nil || tags != "[]" {
		t.Errorf("tags = %q, %v; want []", tags, err)
	}
}

func TestBuildRefusesNoEntries(t *testing.T) {
	db, err := session.CreateWorldIndex(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := Build(context.Background(), db, nil, embed.NewFake(fakeDim), "h1"); err == nil {
		t.Error("Build with no entries succeeded")
	}
}
