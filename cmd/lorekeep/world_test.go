package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lorekeep/internal/embed"
	"lorekeep/internal/lore"
	"lorekeep/internal/session"
	"lorekeep/internal/world"
)

// writeWorld writes a two-place world with no optional files and no lore,
// which validates with five warnings.
func writeWorld(t *testing.T, startPlace string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"places.yaml": "places:\n  - {id: a, name: A, adjacent: [b]}\n  - {id: b, name: B, adjacent: [a]}\n",
		"start.yaml":  "minute: 720\npositions:\n  player: " + startPlace + "\n",
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestWorldValidateExitAndStrict(t *testing.T) {
	valid, broken := writeWorld(t, "a"), writeWorld(t, "z")
	tests := []struct {
		name    string
		args    []string
		fails   bool
		printed string
	}{
		{name: "warnings only", args: []string{"validate", valid}, printed: "is valid, 5 warnings"},
		{name: "warnings with --strict", args: []string{"validate", valid, "--strict"}, fails: true, printed: "warning: items.yaml"},
		{name: "--strict before the directory", args: []string{"validate", "--strict", valid}, fails: true},
		{name: "an error", args: []string{"validate", broken}, fails: true, printed: `error: start.yaml: positions.player: "z"`},
		{name: "no directory", args: []string{"validate"}, fails: true},
		{name: "unknown flag", args: []string{"validate", valid, "--fast"}, fails: true},
		{name: "unknown subcommand", args: []string{"index", valid}, fails: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := worldCmd(tc.args, &out)
			if (err != nil) != tc.fails {
				t.Fatalf("worldCmd error = %v, want failure %v", err, tc.fails)
			}
			if !strings.Contains(out.String(), tc.printed) {
				t.Errorf("output %q lacks %q", out.String(), tc.printed)
			}
		})
	}
}

func TestWorldValidateChecksTheLore(t *testing.T) {
	dir := writeWorld(t, "a")
	lore := "entries:\n  - {id: knot, text: A knot., secret: true, known_by: [maren], stub_topic: a knot}\n"
	if err := os.MkdirAll(filepath.Join(dir, "lore"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lore", "mystery.yaml"), []byte(lore), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := worldCmd([]string{"validate", dir}, &out)
	for _, want := range []string{"knot.canary: a secret needs a canary", `knot.known_by: "maren": unknown character`} {
		if strings.Count(out.String(), want) != 1 {
			t.Errorf("output %q does not have %q once", out.String(), want)
		}
	}
	if strings.Contains(out.String(), "error: lore:") {
		t.Errorf("output %q repeats a lore problem from AttachLore", out.String())
	}
	if err == nil {
		t.Error("worldCmd = nil error, want the lore errors to fail it")
	}
}

func TestWorldBuildWritesTheIndexOfTheWorld(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index", "world.db")
	var out bytes.Buffer
	// Flags may come before the directory too.
	if err := worldCmd([]string{"build", "--provider", "fake", "../../worlddata", "--out", path}, &out); err != nil {
		t.Fatalf("world build: %v", err)
	}
	entries, err := lore.LoadEntries(os.DirFS("../../worlddata"))
	if err != nil {
		t.Fatal(err)
	}
	idx := openBuiltIndex(t, path)
	if len(idx.Entries) != len(entries) || idx.Model != "fake" || idx.Dim != fakeEmbedDim {
		t.Errorf("index of %d entries, model %q, dimension %d; want %d, fake, %d",
			len(idx.Entries), idx.Model, idx.Dim, len(entries), fakeEmbedDim)
	}
	if !strings.Contains(out.String(), "world build: ") {
		t.Errorf("output %q does not report the build", out.String())
	}
	// A rollback journal: reading the index leaves nothing beside it.
	for _, suffix := range []string{"-wal", "-shm", ".building"} {
		if _, err := os.Stat(path + suffix); err == nil {
			t.Errorf("%s left beside the index", suffix)
		}
	}
}

// openBuiltIndex opens the index at path as the world in worlddata expects.
func openBuiltIndex(t *testing.T, path string) *lore.Index {
	t.Helper()
	def, err := world.Load(os.DirFS("../../worlddata"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := session.OpenWorldIndex(path)
	if err != nil {
		t.Fatalf("OpenWorldIndex: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	idx, err := lore.OpenIndex(db, def.ContentHash)
	if err != nil {
		t.Fatalf("OpenIndex: %v", err)
	}
	return idx
}

func TestWorldBuildRefuses(t *testing.T) {
	out := filepath.Join(t.TempDir(), "world.db")
	tests := []struct {
		name string
		args []string
	}{
		{name: "a world with an error", args: []string{"build", writeWorld(t, "z"), "--provider", "fake", "--out", out}},
		{name: "an unknown provider", args: []string{"build", "../../worlddata", "--provider", "openai", "--out", out}},
		{name: "no directory", args: []string{"build", "--provider", "fake", "--out", out}},
		{name: "a second directory", args: []string{"build", "../../worlddata", "--out", out, "other"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := worldCmd(tc.args, &bytes.Buffer{}); err == nil {
				t.Error("world build succeeded, want an error")
			}
			if _, err := os.Stat(out); err == nil {
				t.Error("a refused build left an index behind")
			}
		})
	}
}

// A build whose embedding fails, here an Ollama that answers 500, keeps
// the index it would have replaced.
func TestWorldBuildKeepsTheLastIndexWhenEmbeddingFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "world.db")
	if err := worldCmd([]string{"build", "../../worlddata", "--provider", "fake", "--out", path}, &bytes.Buffer{}); err != nil {
		t.Fatalf("first build: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "model not loaded", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("LOREKEEP_LLM_BASE_URL", srv.URL)
	if err := worldCmd([]string{"build", "../../worlddata", "--provider", "ollama", "--out", path}, &bytes.Buffer{}); err == nil {
		t.Fatal("build with a failing model succeeded")
	}
	if idx := openBuiltIndex(t, path); idx.Model != "fake" {
		t.Errorf("index model %q, want the fake index of the first build", idx.Model)
	}
	if _, err := os.Stat(path + ".building"); err == nil {
		t.Error("the failed build left its file behind")
	}
}

// otherModel is the fake embedder under another model name.
type otherModel struct{ embed.Embedder }

func (otherModel) Model() string { return "other" }

// The world index is built when it is missing, unreadable, stale or
// embedded with another model, and otherwise read as it is.
func TestWorldIndexIsBuiltOnlyWhenNeeded(t *testing.T) {
	def, entries, err := loadWorld("../../worlddata")
	if err != nil {
		t.Fatal(err)
	}
	fake := embed.NewFake(fakeEmbedDim)
	tests := []struct {
		name    string
		prepare func(t *testing.T, path string)
		builds  bool
	}{
		{name: "missing", prepare: func(*testing.T, string) {}, builds: true},
		{name: "current", prepare: func(t *testing.T, path string) { build(t, path, entries, fake, def.ContentHash) }},
		{name: "from other world files", prepare: func(t *testing.T, path string) { build(t, path, entries, fake, "old") }, builds: true},
		{name: "another model", prepare: func(t *testing.T, path string) {
			build(t, path, entries, otherModel{fake}, def.ContentHash)
		}, builds: true},
		{name: "unreadable", prepare: func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte("not a database"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, builds: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), worldIndexFile)
			tc.prepare(t, path)
			idx, why, err := worldIndex(path, def, entries, fake)
			if err != nil {
				t.Fatalf("worldIndex: %v", err)
			}
			if len(idx.Entries) != len(entries) || idx.Model != "fake" {
				t.Errorf("index of %d entries by %q, want %d by fake", len(idx.Entries), idx.Model, len(entries))
			}
			if built := why != ""; built != tc.builds {
				t.Errorf("built = %v (%q), want %v", built, why, tc.builds)
			}
		})
	}
}

// brokenEmbedder fails every call, as an Ollama without the model does.
type brokenEmbedder struct{ embed.Embedder }

func (brokenEmbedder) Embed(context.Context, []string) ([][]float32, error) {
	return nil, errors.New("model not found")
}

func TestWorldIndexFailsWhenItCannotBuild(t *testing.T) {
	def, entries, err := loadWorld("../../worlddata")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), worldIndexFile)
	if _, _, err := worldIndex(path, def, entries, brokenEmbedder{embed.NewFake(fakeEmbedDim)}); err == nil {
		t.Error("worldIndex with a failing embedder: no error")
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("a failed build left an index behind")
	}
}

func build(t *testing.T, path string, entries []lore.Entry, e embed.Embedder, hash string) {
	t.Helper()
	if err := writeIndex(context.Background(), path, entries, e, hash); err != nil {
		t.Fatal(err)
	}
}
