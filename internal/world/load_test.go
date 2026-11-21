package world

import (
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func loadSkeleton(t *testing.T) *Definition {
	t.Helper()
	def, err := Load(os.DirFS("../../worlddata"))
	if err != nil {
		t.Fatalf("Load(worlddata): %v", err)
	}
	return def
}

func TestLoadSkeletonPlacesAreContiguous(t *testing.T) {
	def := loadSkeleton(t)
	if !slices.Contains(def.Places["relay_hall"].Adjacent, "causeway_head") ||
		!slices.Contains(def.Places["causeway_head"].Adjacent, "relay_hall") {
		t.Errorf("places = %+v, want relay_hall and causeway_head adjacent both ways", def.Places)
	}
}

func TestLoadSkeletonMarenCard(t *testing.T) {
	m, ok := loadSkeleton(t).Characters["maren"]
	if !ok {
		t.Fatal("maren missing")
	}
	if m.ID != "maren" || m.Name == "" || m.Trade == "" || m.Persona == "" {
		t.Errorf("maren = %+v, want id, name, trade and persona", m)
	}
}

func TestLoadSkeletonStartState(t *testing.T) {
	s := NewState(loadSkeleton(t))
	if s.Minute != 720 || s.Positions[Player] != "relay_hall" || s.Positions["maren"] != "relay_hall" {
		t.Errorf("start = minute %d, positions %v; want 720 with player and maren in relay_hall", s.Minute, s.Positions)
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
		wantInErr        []string
	}{
		{
			name: "unknown adjacent place", file: "places.yaml",
			data:      "places:\n  - {id: a, name: A, adjacent: [b]}\n  - {id: b, name: B, adjacent: [z]}\n",
			wantInErr: []string{"places.yaml", "places[1].adjacent", `"z"`},
		},
		{
			name: "unknown start place", file: "start.yaml",
			data:      "minute: 720\npositions:\n  player: a\n  maren: z\n",
			wantInErr: []string{"start.yaml", "positions.maren", `"z"`},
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
