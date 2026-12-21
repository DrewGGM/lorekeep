// Package archtest holds fitness functions that scan the source tree for
// architecture rules the linter cannot express.
package archtest

import (
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

const (
	worldStateFile = "internal/session/worldstate.go"
	persistFile    = "internal/mind/persist.go"
	selfDir        = "internal/archtest"
)

// rule forbids a pattern in every non-test Go file except allowed. An optional first
// capture group marks a match to ignore, such as the definition of a function
// whose calls are restricted.
type rule struct {
	name    string
	pattern *regexp.Regexp
	allowed string
}

// FF-9: world tables are written only by session/worldstate.go, which only
// mind/persist.go calls, and world_event is insert-only everywhere.
var rules = []rule{
	{
		name:    "SQL writing a world table",
		pattern: regexp.MustCompile(`(?i)()\b(INSERT(\s+OR\s+\w+)?\s+INTO|REPLACE\s+INTO|UPDATE(\s+OR\s+\w+)?|DELETE\s+FROM)\s+(character_state|item_state|flag|clock|edge|plan_block)\b`),
		allowed: worldStateFile,
	},
	{
		// An upsert or REPLACE overwrites an event row as surely as UPDATE.
		// The upsert must sit in the same string literal as the insert.
		name: "SQL updating, replacing or deleting world_event",
		pattern: regexp.MustCompile(`(?i)()(\b(UPDATE(\s+OR\s+\w+)?|DELETE\s+FROM|REPLACE\s+INTO|INSERT\s+OR\s+REPLACE\s+INTO)\s+world_event\b` +
			"|\\bINTO\\s+world_event\\b[^`\"]*\\bON\\s+CONFLICT\\b[^`\"]*\\bDO\\s+UPDATE\\b)"),
	},
	{
		name:    "call to session.SaveWorld",
		pattern: regexp.MustCompile(`(func\s+)?\bSaveWorld\(`),
		allowed: persistFile,
	},
}

// violations lists "file: rule" for every forbidden match under fsys. Test
// files are skipped: fixtures may write tables directly to set up a case.
func violations(fsys fs.FS) ([]string, error) {
	var found []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && skipDir(p, d.Name()):
			return fs.SkipDir
		case d.IsDir() || path.Ext(p) != ".go" || strings.HasSuffix(p, "_test.go"):
			return nil
		}
		src, err := fs.ReadFile(fsys, p)
		for _, r := range rules {
			if p != r.allowed && matches(r.pattern, string(src)) {
				found = append(found, p+": "+r.name)
			}
		}
		return err
	})
	return found, err
}

func skipDir(p, name string) bool {
	return p == selfDir || name == "node_modules" || (p != "." && strings.HasPrefix(name, "."))
}

func matches(re *regexp.Regexp, src string) bool {
	for _, m := range re.FindAllStringSubmatch(src, -1) {
		if m[1] == "" {
			return true
		}
	}
	return false
}

func TestRepositoryHasNoForbiddenWorldWrites(t *testing.T) {
	found, err := violations(os.DirFS("../.."))
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	for _, v := range found {
		t.Error(v)
	}
}

func TestScannerFlagsEachViolation(t *testing.T) {
	tests := []struct {
		name string
		file string
		src  string
		want int
	}{
		{name: "insert into character_state outside worldstate.go", file: "internal/api/x.go", src: "INSERT INTO character_state (character_id) VALUES (?)", want: 1},
		{name: "insert or replace into item_state", file: "internal/mind/x.go", src: "insert or replace into item_state VALUES (?)", want: 1},
		{name: "update flag", file: "internal/memory/x.go", src: "UPDATE flag SET value = ?", want: 1},
		{name: "delete from clock", file: "cmd/lorekeep/x.go", src: "DELETE FROM clock", want: 1},
		{name: "replace into edge", file: "internal/lore/x.go", src: "REPLACE INTO edge VALUES (?)", want: 1},
		{name: "multi-line insert into plan_block", file: "internal/mind/x.go", src: "INSERT INTO\n\tplan_block (day)", want: 1},
		{name: "world table write inside worldstate.go", file: worldStateFile, src: "INSERT INTO flag (key) VALUES (?)", want: 0},
		{name: "update world_event inside worldstate.go", file: worldStateFile, src: "UPDATE world_event SET type = ?", want: 1},
		{name: "delete from world_event", file: "internal/session/store.go", src: "DELETE FROM world_event", want: 1},
		{name: "insert into world_event", file: worldStateFile, src: "INSERT INTO world_event (type) VALUES (?)", want: 0},
		{name: "insert or replace into world_event", file: worldStateFile, src: "INSERT OR REPLACE INTO world_event (id) VALUES (?)", want: 1},
		{name: "replace into world_event", file: "internal/mind/x.go", src: "REPLACE INTO world_event (id) VALUES (?)", want: 1},
		{name: "upsert into world_event", file: worldStateFile, src: "INSERT INTO world_event (id, type) VALUES (?, ?)\n\tON CONFLICT(id) DO UPDATE SET type = excluded.type", want: 1},
		{name: "insert into world_event that skips a duplicate", file: worldStateFile, src: "INSERT INTO world_event (id) VALUES (?) ON CONFLICT DO NOTHING", want: 0},
		{name: "session.SaveWorld call outside persist.go", file: "internal/api/x.go", src: "session.SaveWorld(tx, rows)", want: 1},
		{name: "unqualified SaveWorld call inside session", file: "internal/session/store.go", src: "return SaveWorld(tx, rows)", want: 1},
		{name: "session.SaveWorld call in persist.go", file: persistFile, src: "session.SaveWorld(tx, rows)", want: 0},
		{name: "SaveWorld definition", file: worldStateFile, src: "func SaveWorld(tx *sql.Tx, rows WorldRows) error", want: 0},
		{name: "read of a world table", file: "internal/api/x.go", src: "SELECT place_id FROM character_state", want: 0},
		{name: "world table write in a test file", file: "internal/session/store_test.go", src: "INSERT INTO flag (key) VALUES (?)", want: 0},
		{name: "violation in a non-Go file", file: "docs/x.md", src: "UPDATE flag SET value = ?", want: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			found, err := violations(fstest.MapFS{tc.file: {Data: []byte(tc.src)}})
			if err != nil {
				t.Fatalf("scan: %v", err)
			}
			if len(found) != tc.want {
				t.Errorf("violations = %v, want %d", found, tc.want)
			}
		})
	}
}
