package world

import (
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func loadWorlddata(t *testing.T) *Definition {
	t.Helper()
	def, err := Load(os.DirFS("../../worlddata"))
	if err != nil {
		t.Fatalf("Load(worlddata): %v", err)
	}
	return def
}

func TestLoadWorlddataPlacesAreContiguous(t *testing.T) {
	def := loadWorlddata(t)
	if !slices.Contains(def.Places["relay_hall"].Adjacent, "causeway_head") ||
		!slices.Contains(def.Places["causeway_head"].Adjacent, "relay_hall") {
		t.Errorf("places = %+v, want relay_hall and causeway_head adjacent both ways", def.Places)
	}
}

func TestLoadWorlddataMarenCard(t *testing.T) {
	m, ok := loadWorlddata(t).Characters["maren"]
	if !ok {
		t.Fatal("maren missing")
	}
	if m.ID != "maren" || m.Name == "" || m.Trade == "" || m.Persona == "" {
		t.Errorf("maren = %+v, want id, name, trade and persona", m)
	}
}

func TestLoadWorlddataStartState(t *testing.T) {
	def := loadWorlddata(t)
	s := NewState(def)
	if s.Minute != 720 || s.Positions[Player] != "causeway_head" {
		t.Errorf("start = minute %d, player at %s; want 720 at causeway_head", s.Minute, s.Positions[Player])
	}
	// World bible §10: everyone starts where block 2 of their schedule is.
	for id, places := range def.Schedules {
		if s.Positions[id] != places[2] {
			t.Errorf("%s starts at %s, want %s from block 2 of the schedule", id, s.Positions[id], places[2])
		}
	}
	if err := CheckInvariants(s); err != nil {
		t.Errorf("start state breaks invariants: %v", err)
	}
}

// miniWorld is a valid world that tests modify one file at a time.
func miniWorld() fstest.MapFS {
	return fstest.MapFS{
		"places.yaml": {Data: []byte("places:\n" +
			"  - {id: a, name: A, adjacent: [b]}\n" +
			"  - {id: b, name: B, adjacent: [a]}\n")},
		"characters/maren.yaml": {Data: []byte("id: maren\nname: Maren\ntrade: cordwright\npersona: Terse.\n")},
		"start.yaml":            {Data: []byte("minute: 720\npositions:\n  player: a\n  maren: b\n")},
	}
}

func TestLoadReadsFromGivenFS(t *testing.T) {
	def, err := Load(miniWorld())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if def.Start.Positions["maren"] != "b" || def.Places["a"].Name != "A" {
		t.Errorf("definition = %+v, want the in-memory world", def)
	}
}

func TestLoadRejects(t *testing.T) {
	tests := []struct {
		name, file, data string
		remove           bool
		wantInErr        []string
	}{
		{
			name: "not YAML", file: "places.yaml",
			data:      "places: [\n",
			wantInErr: []string{"places.yaml"},
		},
		{
			name: "missing required file", file: "start.yaml", remove: true,
			wantInErr: []string{"start.yaml"},
		},
		{
			name: "unknown field", file: "characters/maren.yaml",
			data:      "id: maren\nname: Maren\nmood: grim\n",
			wantInErr: []string{"characters/maren.yaml", "mood"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := miniWorld()
			fsys[tt.file] = &fstest.MapFile{Data: []byte(tt.data)}
			if tt.remove {
				delete(fsys, tt.file)
			}
			_, err := Load(fsys)
			if err == nil {
				t.Fatal("Load = nil error")
			}
			for _, part := range tt.wantInErr {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q does not name %s", err, part)
				}
			}
		})
	}
}

func TestLoadContentHashIsStable(t *testing.T) {
	first, err1 := Load(miniWorld())
	second, err2 := Load(miniWorld())
	if err1 != nil || err2 != nil {
		t.Fatalf("Load: %v, %v", err1, err2)
	}
	if first.ContentHash == "" || first.ContentHash != second.ContentHash {
		t.Errorf("hashes %q and %q, want equal and non-empty", first.ContentHash, second.ContentHash)
	}
}

func TestLoadContentHashChangesWithOneByte(t *testing.T) {
	base, err := Load(miniWorld())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	fsys := miniWorld()
	fsys["characters/maren.yaml"].Data = []byte("id: maren\nname: Maren\ntrade: cordwright\npersona: Terse!\n")
	changed, err := Load(fsys)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if changed.ContentHash == base.ContentHash {
		t.Error("changing one byte left ContentHash unchanged")
	}
}

// The lore is read by package lore, not by Load, but it is world content:
// the world index checks this hash.
func TestLoadContentHashCoversTheLore(t *testing.T) {
	fsys := miniWorld()
	fsys["lore/common.yaml"] = &fstest.MapFile{Data: []byte("entries: []\n")}
	base, err := Load(fsys)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	fsys["lore/common.yaml"] = &fstest.MapFile{Data: []byte("entries: [] \n")}
	changed, err := Load(fsys)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if changed.ContentHash == base.ContentHash {
		t.Error("changing a lore file left ContentHash unchanged")
	}
}
