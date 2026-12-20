// Package session owns the session lifecycle: one SQLite file per session
// under data/sessions and a global registry in data/app.db (ADR-0003).
package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// ErrNotFound is returned for a missing session and for a wrong token alike,
// so a caller cannot use it to probe which identifiers exist (TH-10).
var ErrNotFound = errors.New("session not found")

//go:embed migrations
var migrations embed.FS

const (
	secretBytes = 32 // identifier and token are 256 bits each
	// WAL plus synchronous=NORMAL survives an abrupt stop without corrupting
	// the file (ADR-0003); a corrupt session is discarded, not repaired.
	dsnParams     = "?_journal_mode=WAL&_synchronous=NORMAL&_busy_timeout=5000&_foreign_keys=1"
	sessionSubdir = "sessions"
	appMigrations = "migrations/app"
	sesMigrations = "migrations/session"
	dirPerm       = 0o700
)

// CreateOpts is what the registry records about a new session.
type CreateOpts struct {
	Mode      string
	Arm       json.RawMessage
	Seed      int64
	WorldHash string
	IPHash    string
}

// Store creates, opens and deletes sessions. It keeps each opened session
// database open until Delete or Close.
type Store struct {
	dir  string
	app  *sql.DB
	mu   sync.Mutex
	open map[string]*Session
}

// Session is one open per-session database. The store hands out one
// Session per identifier, so its turn lock covers every request of the
// session.
type Session struct {
	id string
	db *sql.DB
	// seed is the session's seed from the registry, which makes choices
	// such as a fallback line repeatable.
	seed int64
	// arm is the evaluation arm from the registry, empty outside eval mode.
	arm json.RawMessage
	// turnMu guards running, the turn holding the session (turns.go).
	turnMu  sync.Mutex
	running string
}

// OpenStore opens or creates the data directory layout and app.db.
func OpenStore(dataDir string) (*Store, error) {
	dir := filepath.Join(dataDir, sessionSubdir)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return nil, fmt.Errorf("open store %s: %w", dataDir, err)
	}
	app, err := openDB(filepath.Join(dataDir, "app.db"), appMigrations)
	if err != nil {
		return nil, fmt.Errorf("open store %s: %w", dataDir, err)
	}
	return &Store{dir: dir, app: app, open: map[string]*Session{}}, nil
}

// AppDB returns the global database shared by all sessions.
func (s *Store) AppDB() *sql.DB { return s.app }

// Create makes a new session file and registers it. The plain token is
// returned only here; app.db keeps its SHA-256 digest.
func (s *Store) Create(ctx context.Context, opts CreateOpts) (*Session, string, error) {
	id, token := randomHex(), randomHex()
	db, err := openDB(s.path(id), sesMigrations)
	if err != nil {
		return nil, "", fmt.Errorf("create session %s: %w", id, err)
	}
	digest := sha256.Sum256([]byte(token))
	now := time.Now().Unix()
	arm := sql.NullString{String: string(opts.Arm), Valid: len(opts.Arm) > 0}
	_, err = s.app.ExecContext(ctx, `INSERT INTO session
		(id, token_hash, created_at, last_seen_at, ip_hash, mode, arm, seed, world_hash)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, digest[:], now, now, opts.IPHash, opts.Mode, arm, opts.Seed, opts.WorldHash)
	if err != nil {
		return nil, "", errors.Join(fmt.Errorf("register session %s: %w", id, err), db.Close(), s.removeFiles(id))
	}
	sess := &Session{id: id, db: db, seed: opts.Seed, arm: opts.Arm}
	s.mu.Lock()
	s.open[id] = sess
	s.mu.Unlock()
	return sess, token, nil
}

// Open returns the session if token matches the one issued at creation.
// The path is built only from identifiers found in the registry, which this
// package generated, so a hostile id never reaches the file system.
func (s *Store) Open(ctx context.Context, id, token string) (*Session, error) {
	var (
		stored []byte
		seed   int64
		arm    sql.NullString
	)
	err := s.app.QueryRowContext(ctx, `SELECT token_hash, seed, arm FROM session WHERE id = ?`, id).Scan(&stored, &seed, &arm)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("open session %s: %w", id, err)
	}
	digest := sha256.Sum256([]byte(token))
	if subtle.ConstantTimeCompare(digest[:], stored) != 1 {
		return nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.open[id]; ok {
		return sess, nil
	}
	db, err := openDB(s.path(id), sesMigrations)
	if err != nil {
		return nil, fmt.Errorf("open session %s: %w", id, err)
	}
	sess := &Session{id: id, db: db, seed: seed}
	if arm.Valid {
		sess.arm = json.RawMessage(arm.String)
	}
	s.open[id] = sess
	return sess, nil
}

// Delete unregisters the session and removes every file that belongs to it.
func (s *Store) Delete(ctx context.Context, id string) error {
	err := s.app.QueryRowContext(ctx, `DELETE FROM session WHERE id = ? RETURNING id`, id).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err == nil {
		err = s.closeAndRemove(id)
	}
	if err != nil {
		return fmt.Errorf("delete session %s: %w", id, err)
	}
	return nil
}

// closeAndRemove closes the session first because Windows refuses to remove
// a file that is still open.
func (s *Store) closeAndRemove(id string) error {
	s.mu.Lock()
	sess, isOpen := s.open[id]
	delete(s.open, id)
	s.mu.Unlock()
	var closeErr error
	if isOpen {
		closeErr = sess.db.Close()
	}
	return errors.Join(closeErr, s.removeFiles(id))
}

// Close closes every open session and app.db.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	errs := []error{}
	for id, sess := range s.open {
		errs = append(errs, sess.db.Close())
		delete(s.open, id)
	}
	errs = append(errs, s.app.Close())
	return errors.Join(errs...)
}

// ID returns the session identifier.
func (s *Session) ID() string { return s.id }

// Seed is the seed the session was created with.
func (s *Session) Seed() int64 { return s.seed }

// Arm is the evaluation arm the session was created with, as JSON; empty
// for a session created outside eval mode.
func (s *Session) Arm() json.RawMessage { return s.arm }

// Tx runs fn in one transaction: committed if fn returns nil, rolled back
// otherwise.
func (s *Session) Tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("session %s: begin: %w", s.id, err)
	}
	if err := fn(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("session %s: commit: %w", s.id, err)
	}
	return nil
}

func (s *Store) path(id string) string { return filepath.Join(s.dir, id+".db") }

// removeFiles removes the session file together with the WAL and
// shared-memory files SQLite keeps next to it.
func (s *Store) removeFiles(id string) error {
	var errs []error
	base := s.path(id)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(base + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func randomHex() string {
	b := make([]byte, secretBytes)
	// Since Go 1.24 crypto/rand.Read never returns an error; it aborts the
	// program if the system source fails.
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// openDB opens a SQLite file and applies the embedded migrations in dir that
// are newer than its user_version.
func openDB(file, dir string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", file+dsnParams)
	if err != nil {
		return nil, err
	}
	// One connection: a session has a single writer, and SQLite serializes
	// writers anyway; this avoids SQLITE_BUSY between pooled connections.
	db.SetMaxOpenConns(1)
	if err := migrate(db, dir); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

func migrate(db *sql.DB, dir string) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	entries, err := migrations.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		n, err := strconv.Atoi(strings.SplitN(e.Name(), "_", 2)[0])
		if err != nil {
			return fmt.Errorf("migration %s: unnumbered", e.Name())
		}
		if n <= version {
			continue
		}
		if err := applyMigration(db, path.Join(dir, e.Name()), n); err != nil {
			return fmt.Errorf("migration %s: %w", e.Name(), err)
		}
	}
	return nil
}

func applyMigration(db *sql.DB, name string, version int) error {
	body, err := migrations.ReadFile(name)
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(string(body)); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	// PRAGMA takes no bound parameters; version comes from a file name that
	// parsed as an integer.
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, version)); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

// Opened returns the session id if the store has it open. Work that runs
// after a request, such as the background cognition, finds a session this
// way without its token; a deleted session is no longer found.
func (s *Store) Opened(id string) (*Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.open[id]
	return sess, ok
}
