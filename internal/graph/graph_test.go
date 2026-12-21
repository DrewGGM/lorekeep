package graph_test

import (
	"context"
	"database/sql"
	"reflect"
	"testing"

	"lorekeep/internal/graph"
	"lorekeep/internal/session"
)

// edges are shaped like the ones mind saves, with hand-picked values.
var edges = []session.EdgeRow{
	{Src: "maren", Dst: "player", Type: graph.TypeTrust, Weight: 12},
	{Src: "maren", Dst: "tobren", Type: graph.TypeTrust, Weight: 45},
	{Src: "maren", Dst: "tobren", Type: graph.TypeKin, Label: "brother-in-law"},
	{Src: "maren", Dst: "cordwright_workshop", Type: graph.TypeRole, Label: "cordwright"},
	{Src: "maren", Dst: "tesmora_seal", Type: graph.TypeKnows},
	{Src: "maren", Dst: "reading_a_cord", Type: graph.TypeKnows},
	{Src: "tobren", Dst: "maren", Type: graph.TypeKin, Label: "sister-in-law"},
	{Src: "tobren", Dst: "salt_making", Type: graph.TypeKnows},
}

// inSession runs fn with a reader over a session holding edges, and fails if
// reading changed any row.
func inSession(t *testing.T, fn func(t *testing.T, r graph.Reader)) {
	t.Helper()
	store, err := session.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	sess, _, err := store.Create(context.Background(), session.CreateOpts{Mode: "local", WorldHash: "w"})
	if err != nil {
		t.Fatal(err)
	}
	err = sess.Tx(context.Background(), func(tx *sql.Tx) error {
		if err := session.SaveWorld(tx, session.WorldRows{Minute: 720, Edges: edges}); err != nil {
			return err
		}
		var before, after int
		if err := tx.QueryRow(`SELECT total_changes()`).Scan(&before); err != nil {
			return err
		}
		fn(t, graph.NewReader(tx))
		if err := tx.QueryRow(`SELECT total_changes()`).Scan(&after); err != nil {
			return err
		}
		if after != before {
			t.Errorf("reading the graph changed %d rows, want none", after-before)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestTrust(t *testing.T) {
	inSession(t, func(t *testing.T, r graph.Reader) {
		for _, tc := range []struct {
			src, dst string
			want     int
		}{
			{"maren", "player", 12},
			{"maren", "tobren", 45},
			{"tobren", "maren", 0}, // a kin edge only: no trust recorded
			{"nell", "player", 0},
		} {
			if got, err := r.Trust(tc.src, tc.dst); err != nil || got != tc.want {
				t.Errorf("Trust(%s, %s) = %d, %v; want %d", tc.src, tc.dst, got, err, tc.want)
			}
		}
	})
}

func TestKnownLore(t *testing.T) {
	inSession(t, func(t *testing.T, r graph.Reader) {
		got, err := r.KnownLore("maren")
		if want := []string{"reading_a_cord", "tesmora_seal"}; err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("KnownLore(maren) = %v, %v; want %v", got, err, want)
		}
		if got, err := r.KnownLore("sefa"); err != nil || len(got) != 0 {
			t.Errorf("KnownLore(sefa) = %v, %v; want nothing", got, err)
		}
	})
}

func TestNeighborhood(t *testing.T) {
	inSession(t, func(t *testing.T, r graph.Reader) {
		got, err := r.Neighborhood("maren", []string{"tobren", "player", "kitchen", "tobren", "cordwright_workshop", "tesmora_seal"})
		want := []graph.Edge{
			{Type: graph.TypeTrust, Src: "maren", Dst: "tobren", Weight: 45},
			{Type: graph.TypeKin, Src: "maren", Dst: "tobren", Label: "brother-in-law"},
			{Type: graph.TypeTrust, Src: "maren", Dst: "player", Weight: 12},
			{Type: graph.TypeRole, Src: "maren", Dst: "cordwright_workshop", Label: "cordwright"},
		}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Neighborhood = %+v, %v\nwant %+v (no knows edge, each entity once)", got, err, want)
		}
	})
}

func TestRender(t *testing.T) {
	names := map[string]string{"player": "the traveller", "tobren": "Tobren", "cordwright_workshop": "Cordwright's Workshop"}
	got := graph.Render([]graph.Edge{
		{Type: graph.TypeTrust, Src: "maren", Dst: "player", Weight: 12},
		{Type: graph.TypeKin, Src: "maren", Dst: "tobren", Label: "brother-in-law"},
		{Type: graph.TypeRole, Src: "maren", Dst: "cordwright_workshop", Label: "cordwright"},
		{Type: graph.TypeTrust, Src: "maren", Dst: "dalla", Weight: -80},
		{Type: graph.TypeKnows, Src: "maren", Dst: "tesmora_seal"},
	}, names)
	want := []string{
		"You trust the traveller little (12)",
		"Tobren is your brother-in-law",
		"You are the cordwright at Cordwright's Workshop",
		"You distrust dalla deeply (-80)",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Render = %q\nwant %q", got, want)
	}
}

func TestRenderTrustWords(t *testing.T) {
	for _, tc := range []struct {
		weight int
		want   string
	}{
		{-100, "You distrust X deeply (-100)"}, {-75, "You distrust X deeply (-75)"},
		{-74, "You distrust X (-74)"}, {-50, "You distrust X (-50)"},
		{-49, "You distrust X somewhat (-49)"}, {-25, "You distrust X somewhat (-25)"},
		{-24, "You distrust X a little (-24)"}, {-1, "You distrust X a little (-1)"},
		{0, "You trust X little (0)"}, {24, "You trust X little (24)"},
		{25, "You trust X somewhat (25)"}, {49, "You trust X somewhat (49)"},
		{50, "You trust X (50)"}, {74, "You trust X (74)"},
		{75, "You trust X deeply (75)"}, {100, "You trust X deeply (100)"},
	} {
		got := graph.Render([]graph.Edge{{Type: graph.TypeTrust, Dst: "x", Weight: tc.weight}}, map[string]string{"x": "X"})
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("Render(trust %d) = %q, want %q", tc.weight, got, tc.want)
		}
	}
}
