package session_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"

	"lorekeep/internal/session"
)

func openStore(t *testing.T, dir string) *session.Store {
	t.Helper()
	st, err := session.OpenStore(dir)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func create(t *testing.T, st *session.Store) (*session.Session, string) {
	t.Helper()
	sess, token, err := st.Create(context.Background(), session.CreateOpts{Mode: "local", Seed: 7, WorldHash: "w"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return sess, token
}

func tableNames(t *testing.T, q interface {
	Query(string, ...any) (*sql.Rows, error)
}) []string {
	t.Helper()
	rows, err := q.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatalf("scan: %v", err)
		}
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

func TestSessionMigrationCreatesWorldTables(t *testing.T) {
	sess, _ := create(t, openStore(t, t.TempDir()))
	var got []string
	err := sess.Tx(context.Background(), func(tx *sql.Tx) error {
		got = tableNames(t, tx)
		return nil
	})
	if err != nil {
		t.Fatalf("Tx: %v", err)
	}
	want := []string{"character_state", "clock", "edge", "flag", "item_state", "memory", "memory_evidence", "plan_block", "player_action", "turn", "world_event"}
	if !slices.Equal(got, want) {
		t.Errorf("tables = %v, want %v", got, want)
	}
}

func TestAppMigrationsCreateGlobalTables(t *testing.T) {
	st := openStore(t, t.TempDir())
	got := tableNames(t, st.AppDB())
	want := []string{"incident", "session", "trace"}
	if !slices.Equal(got, want) {
		t.Errorf("tables = %v, want %v", got, want)
	}
}

func TestCreateIssues256BitSecrets(t *testing.T) {
	st := openStore(t, t.TempDir())
	a, tokenA := create(t, st)
	b, tokenB := create(t, st)
	for _, s := range []string{a.ID(), tokenA, b.ID(), tokenB} {
		raw, err := hex.DecodeString(s)
		if err != nil || len(raw) != 32 {
			t.Errorf("%q is not 256 bits of hex", s)
		}
	}
	if a.ID() == b.ID() || tokenA == tokenB {
		t.Error("two sessions share an identifier or a token")
	}
}

func TestCreateStoresOnlyTokenDigest(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t, dir)
	sess, token := create(t, st)
	var stored []byte
	if err := st.AppDB().QueryRow(`SELECT token_hash FROM session WHERE id = ?`, sess.ID()).Scan(&stored); err != nil {
		t.Fatalf("read token_hash: %v", err)
	}
	if want := sha256.Sum256([]byte(token)); !bytes.Equal(stored, want[:]) {
		t.Errorf("token_hash = %x, want SHA-256 of the token", stored)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for _, p := range filesNamed(t, dir, "") {
		if bytes.Contains(readFile(t, dir, p), []byte(token)) {
			t.Errorf("plain token found in %s", p)
		}
	}
}

func TestOpenWithIssuedTokenAfterRestart(t *testing.T) {
	dir := t.TempDir()
	first, err := session.OpenStore(dir)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	sess, token, err := first.Create(context.Background(), session.CreateOpts{Mode: "local", Seed: 7})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	got, err := openStore(t, dir).Open(context.Background(), sess.ID(), token)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got.ID() != sess.ID() || got.Seed() != 7 || sess.Seed() != 7 {
		t.Errorf("ID, Seed = %q, %d; want %q, 7 after a restart as at creation", got.ID(), got.Seed(), sess.ID())
	}
}

func TestOpenRefusalsAreIndistinguishable(t *testing.T) {
	st := openStore(t, t.TempDir())
	sess, token := create(t, st)
	tests := []struct {
		name, id, token string
	}{
		{name: "wrong token", id: sess.ID(), token: strings.Repeat("0", 64)},
		{name: "empty token", id: sess.ID(), token: ""},
		{name: "altered token", id: sess.ID(), token: token[1:] + "x"},
		{name: "unknown id", id: strings.Repeat("a", 64), token: token},
		{name: "path traversal id", id: "../app", token: token},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := st.Open(context.Background(), tt.id, tt.token)
			if !errors.Is(err, session.ErrNotFound) || got != nil {
				t.Errorf("Open = (%v, %v), want (nil, ErrNotFound)", got, err)
			}
		})
	}
}

func TestSessionFilesAreIsolated(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t, dir)
	a, _ := create(t, st)
	b, _ := create(t, st)
	before := fingerprint(t, dir, b.ID())
	err := a.Tx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO flag (key, value) VALUES ('door', 'open')`)
		return err
	})
	if err != nil {
		t.Fatalf("write to session a: %v", err)
	}
	if after := fingerprint(t, dir, b.ID()); after != before {
		t.Errorf("session b files changed:\nbefore %s\nafter  %s", before, after)
	}
}

// fingerprint lists size and SHA-256 of every file named after id.
func fingerprint(t *testing.T, dir, id string) string {
	t.Helper()
	var sb strings.Builder
	for _, p := range filesNamed(t, dir, id) {
		data := readFile(t, dir, p)
		fmt.Fprintf(&sb, "%s %d %x; ", p, len(data), sha256.Sum256(data))
	}
	return sb.String()
}

// filesNamed returns the paths under dir, relative to it, of the files whose
// name contains part.
func filesNamed(t *testing.T, dir, part string) []string {
	t.Helper()
	var found []string
	err := fs.WalkDir(os.DirFS(dir), ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.Contains(d.Name(), part) {
			found = append(found, p)
		}
		return err
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	return found
}

func readFile(t *testing.T, dir, rel string) []byte {
	t.Helper()
	data, err := fs.ReadFile(os.DirFS(dir), rel)
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return data
}

func TestDeleteRemovesEveryFileOfTheSession(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t, dir)
	sess, _ := create(t, st)
	if len(filesNamed(t, dir, sess.ID())) == 0 {
		t.Fatal("precondition: Create left no file named after the session")
	}
	if err := st.Delete(context.Background(), sess.ID()); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if left := filesNamed(t, dir, sess.ID()); len(left) > 0 {
		t.Errorf("files left after Delete: %v", left)
	}
}

func TestOpenAfterDeleteIsNotFound(t *testing.T) {
	st := openStore(t, t.TempDir())
	sess, token := create(t, st)
	if err := st.Delete(context.Background(), sess.ID()); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := st.Open(context.Background(), sess.ID(), token); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("Open after Delete: err = %v, want ErrNotFound", err)
	}
}

func TestDeleteUnknownSessionIsNotFound(t *testing.T) {
	st := openStore(t, t.TempDir())
	if err := st.Delete(context.Background(), strings.Repeat("b", 64)); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("Delete: err = %v, want ErrNotFound", err)
	}
}

func TestDatabasePragmas(t *testing.T) {
	st := openStore(t, t.TempDir())
	sess, _ := create(t, st)
	tests := []struct {
		name, pragma, want string
	}{
		{name: "journal is WAL", pragma: "journal_mode", want: "wal"},
		{name: "synchronous is NORMAL", pragma: "synchronous", want: "1"},
	}
	for _, tt := range tests {
		t.Run("session "+tt.name, func(t *testing.T) {
			var got string
			err := sess.Tx(context.Background(), func(tx *sql.Tx) error {
				return tx.QueryRow("PRAGMA " + tt.pragma).Scan(&got)
			})
			if err != nil || got != tt.want {
				t.Errorf("PRAGMA %s = %q (err %v), want %q", tt.pragma, got, err, tt.want)
			}
		})
		t.Run("app "+tt.name, func(t *testing.T) {
			var got string
			err := st.AppDB().QueryRow("PRAGMA " + tt.pragma).Scan(&got)
			if err != nil || got != tt.want {
				t.Errorf("PRAGMA %s = %q (err %v), want %q", tt.pragma, got, err, tt.want)
			}
		})
	}
}

func TestTxRollsBackWhenFnFails(t *testing.T) {
	sess, _ := create(t, openStore(t, t.TempDir()))
	boom := errors.New("boom")
	err := sess.Tx(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO flag (key, value) VALUES ('door', 'open')`); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Tx: err = %v, want boom", err)
	}
	var n int
	err = sess.Tx(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT count(*) FROM flag`).Scan(&n)
	})
	if err != nil || n != 0 {
		t.Errorf("flags after rollback = %d (err %v), want 0", n, err)
	}
}
