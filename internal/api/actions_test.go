//go:build integration

package api_test

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"lorekeep/internal/world"
)

const (
	keyA = "5e1d9c3a-7b2f-4c8e-9a1d-3f6b8e2c4a7d"
	keyB = "6f2e0d4b-8c3a-4d9f-8b2e-4a7c9f3d5b8e"
	keyC = "7a3f1e5c-9d4b-4e0a-9c3f-5b8d0a4e6c9f"
	keyD = "8b4a2f6d-0e5c-4f1b-8d4a-6c9e1b5f7d0a"
)

type actionReply struct {
	Applied map[string]any `json:"applied"`
	Events  []struct {
		Type, Actor, Place string
		Minute             int
		Payload            map[string]string
	} `json:"events"`
	State world.View `json:"state"`
}

func actionsPath(c created) string { return "/v1/sessions/" + c.SessionID + "/actions" }

// act sends one player action with key and checks the reply against the
// contract.
func (h *harness) act(c created, key, body string) reply {
	h.t.Helper()
	header := http.Header{}
	if key != "" {
		header.Set("Idempotency-Key", key)
	}
	rep := h.send(http.MethodPost, actionsPath(c), c.Token, body, header)
	h.check(http.MethodPost, actionsPath(c), rep)
	return rep
}

func (h *harness) applied(c created, key, body string) actionReply {
	h.t.Helper()
	rep := h.act(c, key, body)
	var out actionReply
	if rep.status != http.StatusOK || json.Unmarshal(rep.body, &out) != nil {
		h.t.Fatalf("action %s = %d %s, want 200 with an ActionResult", body, rep.status, rep.body)
	}
	return out
}

func eventTypes(r actionReply) []string {
	var out []string
	for _, e := range r.Events {
		out = append(out, e.Type+" "+e.Actor)
	}
	return out
}

// The four player actions run through the engine: the traveller takes the
// lantern at Tonguehead, walks to the Relay Hall, gives it to Maren and
// waits for the evening ebb, when everyone in the hall leaves for the
// Galley.
func TestActionsApplyTheFourPlayerActions(t *testing.T) {
	h, _, def := newTurnHarness(t, fakeModel())
	c := h.create()

	steps := []struct {
		key, body string
		events    []string
		after     func(v world.View) bool
	}{
		{keyA, `{"type":"take_item","item_id":"lantern"}`, []string{"item_taken player"},
			func(v world.View) bool { return len(v.Carried) == 1 }},
		{keyB, `{"type":"move_to","place_id":"relay_hall"}`, []string{"departed player", "arrived player"},
			func(v world.View) bool { return v.Place.ID == "relay_hall" }},
		{keyC, `{"type":"give_item","item_id":"lantern","to":"maren"}`, []string{"item_given player"},
			func(v world.View) bool { return len(v.Carried) == 0 }},
		{keyD, `{"type":"wait","blocks":1}`, []string{"wait_requested player", "block_started ", "departed ilse", "departed maren"},
			func(v world.View) bool { return v.Minute == 1080 && len(v.Characters) == 0 }},
	}
	for _, st := range steps {
		got := h.applied(c, st.key, st.body)
		if !slices.Equal(eventTypes(got), st.events) || !st.after(got.State) {
			t.Errorf("%s = events %v, state %+v; want events %v", st.body, eventTypes(got), got.State, st.events)
		}
	}

	s := h.worldState(c, def)
	if s.Holders["lantern"] != (world.Holder{Entity: "maren"}) || s.Positions["maren"] != "kitchen" {
		t.Errorf("stored state: lantern %+v, maren at %s; want the lantern with maren in the kitchen", s.Holders["lantern"], s.Positions["maren"])
	}
	var maren, galley int
	h.tx(c, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT count(*) FILTER (WHERE owner_id = 'maren' AND text LIKE 'The traveller gave%'),
			count(*) FILTER (WHERE owner_id = 'odran' AND text LIKE 'Maren Ostry arrived at the Galley%') FROM memory`).Scan(&maren, &galley)
	})
	// Odran is in the Galley at the boundary and sees Maren arrive (Q-20).
	if maren != 1 || galley != 1 {
		t.Errorf("memories: maren of the gift %d, odran of her arrival %d; want 1 and 1", maren, galley)
	}
}

func TestActionsRefusedChangeNothing(t *testing.T) {
	tests := []struct {
		name, body string
		details    map[string]any
	}{
		{name: "a place that is not next to this one", body: `{"type":"move_to","place_id":"kitchen"}`,
			details: map[string]any{"code": "PRECONDITION_FAILED", "precondition": "adjacent"}},
		{name: "an item that does not exist", body: `{"type":"take_item","item_id":"rope"}`,
			details: map[string]any{"code": "UNKNOWN_ENTITY"}},
		{name: "an item the traveller does not hold", body: `{"type":"give_item","item_id":"string_fragment","to":"nell"}`,
			details: map[string]any{"code": "PRECONDITION_FAILED", "precondition": "holds"}},
		{name: "three blocks of waiting", body: `{"type":"wait","blocks":3}`,
			details: map[string]any{"code": "PRECONDITION_FAILED", "precondition": "blocks"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, _, def := newTurnHarness(t, fakeModel())
			h = h.on(t)
			c := h.create()
			before := h.worldState(c, def)
			rep := h.act(c, keyA, tc.body)
			var env struct {
				Error struct {
					Code    string
					Details map[string]any
				}
			}
			if rep.status != http.StatusConflict || json.Unmarshal(rep.body, &env) != nil ||
				env.Error.Code != "ACTION_REJECTED" || !reflect.DeepEqual(env.Error.Details, tc.details) {
				t.Fatalf("got %d %s, want 409 ACTION_REJECTED with %v", rep.status, rep.body, tc.details)
			}
			if after := h.worldState(c, def); !reflect.DeepEqual(after, before) {
				t.Errorf("state changed from %+v to %+v", before, after)
			}
		})
	}
}

// A retried Idempotency-Key never applies the action twice (architecture
// section 12).
func TestActionsIdempotency(t *testing.T) {
	h, _, def := newTurnHarness(t, fakeModel())
	c := h.create()
	move := `{"type":"move_to","place_id":"relay_hall"}`
	first := h.act(c, keyA, move)
	// Walking back changes the state, so a second run of the first move
	// would now fail: the repeat must be the stored reply.
	h.applied(c, keyB, `{"type":"move_to","place_id":"causeway_head"}`)
	again := h.act(c, keyA, move)
	if again.status != first.status || string(again.body) != string(first.body) {
		t.Errorf("repeat = %d %s\nwant the first reply %d %s", again.status, again.body, first.status, first.body)
	}
	if at := h.worldState(c, def).Positions[world.Player]; at != "causeway_head" {
		t.Errorf("the traveller is at %s, want causeway_head: the repeat moved them again", at)
	}
	var events int
	h.tx(c, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT count(*) FROM world_event WHERE turn_id = 'act:' || ?`, keyA).Scan(&events)
	})
	if events != 2 {
		t.Errorf("events stored under the first key = %d, want its departure and arrival once", events)
	}

	refused := h.act(c, keyC, `{"type":"take_item","item_id":"rope"}`)
	if again := h.act(c, keyC, `{"type":"take_item","item_id":"rope"}`); string(again.body) != string(refused.body) {
		t.Errorf("repeated refusal = %s, want the stored %s", again.body, refused.body)
	}
	if rep := h.act(c, keyA, `{"type":"move_to","place_id":"saltpans"}`); rep.status != http.StatusConflict ||
		errorCode(t, rep) != "TURN_ID_CONFLICT" {
		t.Errorf("same key, other body = %d %s, want 409 TURN_ID_CONFLICT", rep.status, rep.body)
	}
}

func TestActionsRejectInvalidRequests(t *testing.T) {
	h, _, _ := newTurnHarness(t, fakeModel())
	c := h.create()
	tests := []struct {
		name, key, body, field string
	}{
		{name: "no Idempotency-Key", body: `{"type":"wait","blocks":1}`, field: "Idempotency-Key"},
		{name: "a key that is not a UUID", key: "act-1", body: `{"type":"wait","blocks":1}`, field: "Idempotency-Key"},
		{name: "a character's action", key: keyA, body: `{"type":"adjust_trust"}`, field: "type"},
		{name: "no type", key: keyA, body: `{"place_id":"relay_hall"}`, field: "type"},
		{name: "an argument players do not send", key: keyA, body: `{"type":"wait","lore_id":"x"}`, field: "lore_id"},
		{name: "a place that is no identifier", key: keyA, body: `{"type":"move_to","place_id":"Relay Hall"}`, field: "place_id"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rep := h.on(t).act(c, tc.key, tc.body)
			var env struct {
				Error struct{ Details map[string]any }
			}
			if rep.status != http.StatusBadRequest || errorCode(t, rep) != "INVALID_REQUEST" ||
				json.Unmarshal(rep.body, &env) != nil || env.Error.Details["field"] != tc.field {
				t.Errorf("got %d %s, want 400 INVALID_REQUEST on %s", rep.status, rep.body, tc.field)
			}
		})
	}
}

// An action while a turn runs would load the state the turn is about to
// overwrite, so it is refused with TURN_IN_PROGRESS, like a second turn.
func TestActionsShareTheTurnLock(t *testing.T) {
	g := &gate{Client: fakeModel(), entered: make(chan struct{}), release: make(chan struct{})}
	h, _, def := newTurnHarness(t, g)
	c := h.create()
	first := make(chan reply, 1)
	go func() {
		first <- h.send(http.MethodPost, turnPath(c), c.Token, turnBody(turnA, "nell", "Good evening."), nil)
	}()
	<-g.entered
	rep := h.act(c, keyA, `{"type":"move_to","place_id":"relay_hall"}`)
	close(g.release)
	if rep.status != http.StatusConflict || errorCode(t, rep) != "TURN_IN_PROGRESS" {
		t.Errorf("action during a turn = %d %s, want 409 TURN_IN_PROGRESS", rep.status, rep.body)
	}
	if rep := <-first; rep.status != http.StatusOK {
		t.Fatalf("turn = %d %s, want 200", rep.status, rep.body)
	}
	if at := h.worldState(c, def).Positions[world.Player]; at != "causeway_head" {
		t.Errorf("the traveller is at %s, want causeway_head", at)
	}
	// The lock is free again, and the same key now runs.
	h.applied(c, keyA, `{"type":"move_to","place_id":"relay_hall"}`)
}

// A wait of two blocks crosses two boundaries, and each is observed with
// where everyone is right after it (Q-20). At the evening ebb Ilse and Maren
// leave the hall together for the Galley; at the night flood Ilse comes
// back. Ilse sees Maren reach the Galley, but not leave the hall, since she
// left it at the same moment; with the state of the end of the wait she
// would have.
func TestActionsWaitObservesEachBoundary(t *testing.T) {
	h, _, _ := newTurnHarness(t, fakeModel())
	c := h.create()
	h.applied(c, keyA, `{"type":"move_to","place_id":"relay_hall"}`)
	waited := h.applied(c, keyB, `{"type":"wait","blocks":2}`)
	if waited.State.Minute != 1440 {
		t.Errorf("minute after the wait = %d, want 1440", waited.State.Minute)
	}
	// The traveller sees Ilse and Maren leave, not where they went.
	for _, e := range waited.Events {
		if e.Type == "departed" && len(e.Payload) != 0 {
			t.Errorf("%s left with payload %v, want none shown to the traveller", e.Actor, e.Payload)
		}
	}
	var left, arrived int
	h.tx(c, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT count(*) FILTER (WHERE text LIKE 'Maren Ostry left Relay Hall%'),
			count(*) FILTER (WHERE text LIKE 'Maren Ostry arrived at the Galley%') FROM memory WHERE owner_id = 'ilse'`).Scan(&left, &arrived)
	})
	if left != 0 || arrived != 1 {
		t.Errorf("Ilse remembers Maren leaving the hall %d times and reaching the Galley %d; want 0 and 1", left, arrived)
	}
}
