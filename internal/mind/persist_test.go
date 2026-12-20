package mind_test

import (
	"context"
	"database/sql"
	"os"
	"reflect"
	"testing"

	"lorekeep/internal/mind"
	"lorekeep/internal/session"
	"lorekeep/internal/world"
)

func newSession(t *testing.T) *session.Session {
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
	return sess
}

func worlddata(t *testing.T) *world.Definition {
	t.Helper()
	def, err := world.Load(os.DirFS("../../worlddata"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return def
}

// fullState has a row in every world table, with items moved to each kind of
// holder, trust changed and added, and two plan blocks for one character.
// Like the engine, it never removes an item or a trust edge.
func fullState(def *world.Definition) world.State {
	s := world.NewState(def)
	s.Minute = 790
	s.Positions["maren"] = "causeway_head"
	s.Holders["string_fragment"] = world.Holder{Entity: "maren"}
	s.Holders["lantern"] = world.Holder{Entity: world.Player}
	s.Holders["salt_cake"] = world.Holder{Place: "kitchen"}
	s.Flags = map[string]string{"bell_rung": "yes", "tide": "low"}
	s.Trust[world.Edge{Src: "maren", Dst: world.Player}] = 15
	s.Trust[world.Edge{Src: world.Player, Dst: "maren"}] = -5
	s.Knows = map[world.EntityID]map[world.LoreID]bool{"maren": {"tesmora_knot": true, "relay_code": true}}
	s.Plans = map[world.EntityID][]world.PlanBlock{"maren": {
		{Day: 1, StartMinute: 720, EndMinute: 780, Place: "relay_hall", Activity: "tying cords", Source: "schedule"},
		{Day: 1, StartMinute: 780, EndMinute: 840, Place: "causeway_head", Activity: "watching the tide", Source: "replan"},
	}}
	return s
}

func save(t *testing.T, sess *session.Session, s world.State, events []world.Event) error {
	t.Helper()
	return sess.Tx(context.Background(), func(tx *sql.Tx) error {
		return mind.SaveState(tx, s, events, "turn-1")
	})
}

func load(t *testing.T, sess *session.Session, def *world.Definition) world.State {
	t.Helper()
	var got world.State
	err := sess.Tx(context.Background(), func(tx *sql.Tx) error {
		var err error
		got, err = mind.LoadState(tx, def)
		return err
	})
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	return got
}

func TestSaveLoadRoundTrip(t *testing.T) {
	def := worlddata(t)
	start, full := world.NewState(def), fullState(def)
	replanned := fullState(def)
	replanned.Plans = map[world.EntityID][]world.PlanBlock{"maren": full.Plans["maren"][1:]}
	tests := []struct {
		name   string
		before *world.State
		state  world.State
	}{
		{name: "start state", state: start},
		{name: "items, flags, trust, knows and plans", state: full},
		{name: "full state saved over the start state", before: &start, state: full},
		{name: "replan that drops a plan block", before: &full, state: replanned},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sess := newSession(t)
			if tc.before != nil {
				if err := save(t, sess, *tc.before, nil); err != nil {
					t.Fatalf("SaveState(before): %v", err)
				}
			}
			if err := save(t, sess, tc.state, nil); err != nil {
				t.Fatalf("SaveState: %v", err)
			}
			if got := load(t, sess, def); !reflect.DeepEqual(got, tc.state) {
				t.Errorf("LoadState = %+v\nwant %+v", got, tc.state)
			}
		})
	}
}

func TestSaveStateRollsBackStateWhenEventsFail(t *testing.T) {
	def := worlddata(t)
	sess := newSession(t)
	start := world.NewState(def)
	if err := save(t, sess, start, nil); err != nil {
		t.Fatalf("SaveState(start): %v", err)
	}
	err := sess.Tx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`CREATE TRIGGER refuse_events BEFORE INSERT ON world_event
			BEGIN SELECT RAISE(ABORT, 'events refused'); END`)
		return err
	})
	if err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	moved, events, rej := world.Apply(start, world.Action{Type: "move_to", Actor: "maren", Place: "causeway_head"})
	if rej != nil {
		t.Fatalf("Apply: %+v", rej)
	}
	if err := save(t, sess, moved, events); err == nil {
		t.Fatal("SaveState succeeded, want the event insert to fail")
	}
	if got := load(t, sess, def); !reflect.DeepEqual(got, start) {
		t.Errorf("state after failed save = %+v, want the start state %+v", got, start)
	}
}

func TestSaveStateStoresEventsWithTurnID(t *testing.T) {
	def := worlddata(t)
	sess := newSession(t)
	moved, events, rej := world.Apply(world.NewState(def), world.Action{Type: "move_to", Actor: "maren", Place: "causeway_head"})
	if rej != nil {
		t.Fatalf("Apply: %+v", rej)
	}
	if err := save(t, sess, moved, events); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	type row struct{ typ, actor, place, payload, turn string }
	var got []row
	err := sess.Tx(context.Background(), func(tx *sql.Tx) error {
		rs, err := tx.Query(`SELECT type, actor_id, place_id, payload, turn_id FROM world_event ORDER BY id`)
		if err != nil {
			return err
		}
		defer func() { _ = rs.Close() }()
		for rs.Next() {
			var r row
			if err := rs.Scan(&r.typ, &r.actor, &r.place, &r.payload, &r.turn); err != nil {
				return err
			}
			got = append(got, r)
		}
		return rs.Err()
	})
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	want := []row{
		{"departed", "maren", "relay_hall", `{"to":"causeway_head"}`, "turn-1"},
		{"arrived", "maren", "causeway_head", `{"from":"relay_hall"}`, "turn-1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}
}

// The kin and role bonds of the world reach the edge table, where the
// graph reads them, although world.State does not hold them.
func TestSaveStateWritesTheBonds(t *testing.T) {
	sess := newSession(t)
	if err := save(t, sess, world.NewState(worlddata(t)), nil); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	var kin, roles int
	var label string
	err := sess.Tx(context.Background(), func(tx *sql.Tx) error {
		if err := tx.QueryRow(`SELECT label FROM edge WHERE src = 'maren' AND dst = 'tobren' AND type = 'kin'`).Scan(&label); err != nil {
			return err
		}
		return tx.QueryRow(`SELECT count(*) FILTER (WHERE type = 'kin'), count(*) FILTER (WHERE type = 'role') FROM edge`).Scan(&kin, &roles)
	})
	if err != nil || label != "brother-in-law" || kin != 2 || roles != 6 {
		t.Errorf("kin maren -> tobren %q, %d kin and %d role edges, %v; want brother-in-law, 2 and 6", label, kin, roles, err)
	}
}
