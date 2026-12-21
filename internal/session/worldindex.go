package session

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	worldMigrations = "migrations/world"
	// buildingSuffix names the file WriteWorldIndex fills before it
	// replaces the index.
	buildingSuffix = ".building"
	// worldIndexDSN opens the index for reading only: the server never
	// writes it (architecture section 7).
	worldIndexDSN = "?_busy_timeout=5000&_query_only=1"
)

// CreateWorldIndex creates an empty world index at path with the current
// schema, replacing any index already there and creating its directory if
// needed.
func CreateWorldIndex(path string) (*sql.DB, error) {
	db, err := createWorldIndex(path)
	if err != nil {
		return nil, fmt.Errorf("create world index %s: %w", path, err)
	}
	return db, nil
}

func createWorldIndex(path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), dirPerm); err != nil {
		return nil, err
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := removeIfThere(path + suffix); err != nil {
			return nil, err
		}
	}
	db, err := openDB(path, worldMigrations)
	if err != nil {
		return nil, err
	}
	// Back to a rollback journal, so readers of the finished file leave no
	// -wal or -shm next to it and a read-only directory still works.
	if _, err := db.Exec(`PRAGMA journal_mode = DELETE`); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

// WriteWorldIndex creates a world index beside path, lets fill write it and
// only then moves it over path, so a fill that fails keeps the index that
// was there.
func WriteWorldIndex(path string, fill func(*sql.DB) error) error {
	tmp := path + buildingSuffix
	db, err := CreateWorldIndex(tmp)
	if err != nil {
		return err
	}
	err = errors.Join(fill(db), db.Close())
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("write world index %s: %w", path, err), removeIfThere(tmp))
	}
	return nil
}

func removeIfThere(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// OpenWorldIndex opens the world index at path for reading. It fails if the
// file is missing or was built with another schema, either of which
// `lorekeep world build` fixes.
func OpenWorldIndex(path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("open world index: %w (run lorekeep world build)", err)
	}
	db, err := sql.Open("sqlite", path+worldIndexDSN)
	if err != nil {
		return nil, err
	}
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return nil, errors.Join(fmt.Errorf("open world index %s: %w", path, err), db.Close())
	}
	if want := latestMigration(worldMigrations); version != want {
		return nil, errors.Join(fmt.Errorf("open world index %s: schema %d, want %d (run lorekeep world build)",
			path, version, want), db.Close())
	}
	return db, nil
}

// latestMigration is the number of the last migration in dir. The
// migrations are embedded and named NNNN_name.sql, which migrate checks
// whenever a database is created.
func latestMigration(dir string) int {
	entries, _ := migrations.ReadDir(dir)
	n, _ := strconv.Atoi(strings.SplitN(entries[len(entries)-1].Name(), "_", 2)[0])
	return n
}
