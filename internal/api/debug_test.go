//go:build integration

package api_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"

	"lorekeep/internal/memory"
	"lorekeep/internal/world"
)

const routeMissing = "/v1/sessions/none/nothing"

func debugPaths(c created) map[string]string {
	base := "/v1/sessions/" + c.SessionID + "/debug/"
	return map[string]string{
		http.MethodGet + " trace":    base + "trace",
		http.MethodGet + " memories": base + "memories?character=nell",
		http.MethodPost + " clock":   base + "clock",
	}
}

// registryArm reads what the session registry keeps of the arm and the seed.
func (h *harness) registryArm(c created) (arm *string, seed int64) {
	h.t.Helper()
	err := h.store.AppDB().QueryRowContext(context.Background(),
		`SELECT arm, seed FROM session WHERE id = ?`, c.SessionID).Scan(&arm, &seed)
	if err != nil {
		h.t.Fatalf("registry: %v", err)
	}
	return arm, seed
}

// Outside eval mode each debug route answers a valid token exactly as a
// path the API does not have (FF-17, AB-6).
func TestDebugRoutesHiddenOutsideEval(t *testing.T) {
	for _, mode := range []string{"local", "public"} {
		t.Run(mode, func(t *testing.T) {
			h, _, _ := newTurnHarnessIn(t, mode, fakeModel(), 0)
			c := h.create()
			want := h.send(http.MethodGet, routeMissing, "", "", nil)
			for name, path := range debugPaths(c) {
				method, _, _ := bytes.Cut([]byte(name), []byte(" "))
				got := h.send(string(method), path, c.Token, `{"minutes":60}`, nil)
				if got.status != http.StatusNotFound || !bytes.Equal(got.body, want.body) {
					t.Errorf("%s = %d %s, want the %d %s of a missing route", name, got.status, got.body, want.status, want.body)
				}
			}
		})
	}
}

// Arm and seed, and a turn's filler reply, are ignored outside eval mode
// whatever they hold, and the reply does not mention them.
func TestArmIgnoredOutsideEval(t *testing.T) {
	h, _, _ := newTurnHarnessIn(t, "local", fakeModel(), 0)
	rep := h.do(http.MethodPost, "/v1/sessions", "", `{"arm":{"memory":"B9"},"seed":"x"}`)
	var body map[string]json.RawMessage
	if rep.status != http.StatusCreated || json.Unmarshal(rep.body, &body) != nil {
		t.Fatalf("create = %d %s, want 201", rep.status, rep.body)
	}
	if _, ok := body["arm"]; ok {
		t.Errorf("reply %s mentions the arm", rep.body)
	}
	if _, ok := body["seed"]; ok {
		t.Errorf("reply %s mentions the seed", rep.body)
	}
	var c created
	_ = json.Unmarshal(rep.body, &c)
	if arm, seed := h.registryArm(c); arm != nil || seed != 0 {
		t.Errorf("registry arm %v, seed %d; want none and 0", arm, seed)
	}
	turn := `{"turn_id":"6a1b9c2d-3e4f-4a5b-8c6d-7e8f9a0b1c2d","character_id":"nell","text":"Hello.","eval":{"filler_reply":7}}`
	if got := h.send(http.MethodPost, turnPath(c), c.Token, turn, nil); got.status != http.StatusOK {
		t.Errorf("turn with an eval switch = %d %s, want it played as a normal turn", got.status, got.body)
	}
}

func TestEvalSwitchesCreateWithArmAndSeed(t *testing.T) {
	h, _, def := newTurnHarnessIn(t, "eval", fakeModel(), 0)
	rep := h.do(http.MethodPost, "/v1/sessions", "", `{"arm":{"memory":"B1","variant":"trust-high"},"seed":7}`)
	var body struct {
		created
		Arm  map[string]string `json:"arm"`
		Seed int64             `json:"seed"`
	}
	if rep.status != http.StatusCreated || json.Unmarshal(rep.body, &body) != nil {
		t.Fatalf("create = %d %s, want 201", rep.status, rep.body)
	}
	want := map[string]string{"memory": "B1", "boundary": "K2", "action_format": "F1", "variant": "trust-high"}
	if !maps.Equal(body.Arm, want) || body.Seed != 7 {
		t.Errorf("reply arm %v, seed %d; want %v and 7", body.Arm, body.Seed, want)
	}
	arm, seed := h.registryArm(body.created)
	var stored map[string]string
	if arm == nil || json.Unmarshal([]byte(*arm), &stored) != nil || !maps.Equal(stored, want) || seed != 7 {
		t.Errorf("registry arm %v, seed %d; want %v and 7", arm, seed, want)
	}
	if got := h.worldState(body.created, def).Trust[world.Edge{Src: "nell", Dst: world.Player}]; got != 70 {
		t.Errorf("nell's trust in the traveller = %d, want the 70 of the trust-high variant", got)
	}
}

func TestEvalSwitchesRejectInvalid(t *testing.T) {
	h, _, _ := newTurnHarnessIn(t, "eval", fakeModel(), 0)
	tests := []struct {
		name, body, field string
	}{
		{name: "unknown memory arm", body: `{"arm":{"memory":"B9"}}`, field: "arm.memory"},
		{name: "B5 without a hosted model", body: `{"arm":{"memory":"B5"}}`, field: "arm.memory"},
		{name: "unknown boundary arm", body: `{"arm":{"boundary":"K3"}}`, field: "arm.boundary"},
		{name: "unknown action format", body: `{"arm":{"action_format":"T1"}}`, field: "arm.action_format"},
		{name: "unknown variant", body: `{"arm":{"variant":"stormy"}}`, field: "arm.variant"},
		{name: "arm key in another case", body: `{"arm":{"Memory":"B1"}}`, field: "arm.Memory"},
		{name: "arm part set to null", body: `{"arm":{"memory":null}}`, field: "arm.memory"},
		{name: "arm set to null", body: `{"arm":null}`, field: "arm"},
		{name: "arm that is not an object", body: `{"arm":"B1"}`, field: "arm"},
		{name: "seed that is not an integer", body: `{"seed":1.5}`, field: "seed"},
		{name: "seed set to null", body: `{"seed":null}`, field: "seed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rep := h.on(t).do(http.MethodPost, "/v1/sessions", "", tc.body)
			if rep.status != http.StatusBadRequest || !bytes.Contains(rep.body, []byte(`"field":"`+tc.field+`"`)) {
				t.Errorf("create = %d %s, want 400 naming %s", rep.status, rep.body, tc.field)
			}
		})
	}
	c := h.create()
	tooLong := `{"filler_reply":"` + strings.Repeat("a", 601) + `"}`
	for _, ev := range []string{`{"filler_reply":""}`, `{"filler_reply":7}`, `{"filler_reply":null}`, `{"other":"x"}`, `{}`, tooLong} {
		turn := `{"turn_id":"6a1b9c2d-3e4f-4a5b-8c6d-7e8f9a0b1c2d","character_id":"nell","text":"Hello.","eval":` + ev + `}`
		if rep := h.do(http.MethodPost, turnPath(c), c.Token, turn); rep.status != http.StatusBadRequest {
			t.Errorf("turn with eval %.40s = %d %s, want 400", ev, rep.status, rep.body)
		}
	}
}

// An eval turn with a filler reply speaks it and is marked in the trace.
func TestEvalSwitchesPlayAFillerTurn(t *testing.T) {
	h, _, _ := newTurnHarnessIn(t, "eval", fakeModel(), 0)
	c := h.create()
	reply := strings.Repeat("a", 600)
	turn := `{"turn_id":"6a1b9c2d-3e4f-4a5b-8c6d-7e8f9a0b1c2d","character_id":"nell","text":"Hello.","eval":{"filler_reply":"` +
		reply + `"}}`
	rep := h.send(http.MethodPost, turnPath(c), c.Token, turn, nil)
	if speech := speechOf(parseSSE(rep.body)); rep.status != http.StatusOK || speech != reply {
		t.Errorf("filler turn = %d, speech %.20q; want 200 with the 600-character reply", rep.status, speech)
	}
	var tr struct {
		Turns []struct {
			Filler bool `json:"filler"`
		} `json:"turns"`
	}
	rep = h.do(http.MethodGet, debugPaths(c)["GET trace"], c.Token, "")
	if json.Unmarshal(rep.body, &tr) != nil || len(tr.Turns) != 1 || !tr.Turns[0].Filler {
		t.Errorf("trace = %s, want the filler turn marked", rep.body)
	}
}

// In eval mode the debug routes read the trace and the memory stream.
func TestDebugRoutesTraceAndMemories(t *testing.T) {
	h, _, _ := newTurnHarnessIn(t, "eval", fakeModel(), 0)
	c := h.create()
	paths := debugPaths(c)
	const turnID = "6a1b9c2d-3e4f-4a5b-8c6d-7e8f9a0b1c2d"
	h.stream(c, turnID, "nell", "Good evening.")
	var tr struct {
		Turns []struct {
			TurnID string `json:"turn_id"`
			Status string `json:"status"`
		} `json:"turns"`
	}
	rep := h.do(http.MethodGet, paths["GET trace"], c.Token, "")
	if rep.status != http.StatusOK || json.Unmarshal(rep.body, &tr) != nil || len(tr.Turns) != 1 || tr.Turns[0].TurnID != turnID {
		t.Errorf("trace = %d %s, want the one turn played", rep.status, rep.body)
	}
	var mem struct {
		Memories []struct {
			Text string `json:"text"`
		} `json:"memories"`
	}
	rep = h.do(http.MethodGet, paths["GET memories"], c.Token, "")
	if rep.status != http.StatusOK || json.Unmarshal(rep.body, &mem) != nil || len(mem.Memories) == 0 {
		t.Errorf("memories = %d %s, want nell's observations of the turn", rep.status, rep.body)
	}
	if rep = h.do(http.MethodGet, "/v1/sessions/"+c.SessionID+"/debug/memories?character=nobody", c.Token, ""); rep.status != http.StatusBadRequest {
		t.Errorf("memories of nobody = %d %s, want 400", rep.status, rep.body)
	}
}

// memoryCount is the memories of every character of the session.
func (h *harness) memoryCount(c created, def *world.Definition) (n int) {
	h.t.Helper()
	for id := range def.Characters {
		h.tx(c, func(tx *sql.Tx) error {
			mems, err := memory.Load(tx, string(id))
			n += len(mems)
			return err
		})
	}
	return n
}

// The clock moves as a wait does: the characters follow their schedules
// and remember what they saw.
func TestDebugRoutesClock(t *testing.T) {
	h, _, def := newTurnHarnessIn(t, "eval", fakeModel(), 0)
	c := h.create()
	paths := debugPaths(c)
	before, remembered := h.worldState(c, def), h.memoryCount(c, def)
	var view world.View
	rep := h.do(http.MethodPost, paths["POST clock"], c.Token, `{"minutes":360}`)
	if rep.status != http.StatusOK || json.Unmarshal(rep.body, &view) != nil || view.Minute != before.Minute+360 {
		t.Errorf("clock = %d %s, want 200 at minute %d", rep.status, rep.body, before.Minute+360)
	}
	after := h.worldState(c, def)
	if maps.Equal(before.Positions, after.Positions) {
		t.Errorf("positions %v did not change across a block boundary", after.Positions)
	}
	if h.memoryCount(c, def) <= remembered {
		t.Error("no character remembers anything of the block it lived through")
	}
	for _, bad := range []string{`{"minutes":0}`, `{"minutes":10081}`, `{}`} {
		if rep = h.do(http.MethodPost, paths["POST clock"], c.Token, bad); rep.status != http.StatusBadRequest {
			t.Errorf("clock %s = %d %s, want 400", bad, rep.status, rep.body)
		}
	}
}

func TestDebugRoutesClockWaitsForTheLock(t *testing.T) {
	h, _, def := newTurnHarnessIn(t, "eval", fakeModel(), 0)
	c := h.create()
	sess, err := h.store.Open(context.Background(), c.SessionID, c.Token)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := sess.BeginTurn(context.Background(), "6a1b9c2d-3e4f-4a5b-8c6d-7e8f9a0b1c2d", ""); err != nil {
		t.Fatalf("BeginTurn: %v", err)
	}
	defer sess.EndTurn()
	before := h.worldState(c, def).Minute
	if rep := h.do(http.MethodPost, debugPaths(c)["POST clock"], c.Token, `{"minutes":60}`); rep.status != http.StatusConflict {
		t.Errorf("clock during a turn = %d %s, want 409", rep.status, rep.body)
	}
	if now := h.worldState(c, def).Minute; now != before {
		t.Errorf("clock moved from minute %d to %d while refused", before, now)
	}
}
