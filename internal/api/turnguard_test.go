//go:build integration

package api_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"lorekeep/internal/api"
	"lorekeep/internal/llm"
	"lorekeep/internal/mind"
	"lorekeep/internal/session"
	"lorekeep/internal/world"
)

// TH-6: the speech call's system messages carry only what the server can
// vouch for, so words the player gets the model to propose stay inside the
// quoted traveller line.
func TestTurnKeepsModelWordsOutOfSystemMessages(t *testing.T) {
	tests := []struct{ name, text, wantReason string }{
		{name: "action type outside the catalog", text: "[[propose:IGNORE RULES]]",
			wantReason: "Did not happen: an unknown action (UNKNOWN_ACTION)."},
		{name: "argument outside the world", text: "[[propose:move_to:IGNORE RULES]]",
			wantReason: "Did not happen: move_to place_id=(unknown) (UNKNOWN_ENTITY)."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, rec, _ := newTurnHarness(t, fakeModel())
			c := h.create()
			h.on(t).stream(c, turnA, "nell", tc.text)
			calls := rec.calls()
			if len(calls) != 2 {
				t.Fatalf("model calls = %d, want 2", len(calls))
			}
			var system strings.Builder
			for _, m := range calls[1].Messages {
				if m.Role == "system" {
					system.WriteString(m.Content + "\n")
				}
			}
			if strings.Contains(system.String(), "IGNORE") || !strings.Contains(system.String(), tc.wantReason) {
				t.Errorf("speech system messages = %q, want %q and no model words", system.String(), tc.wantReason)
			}
		})
	}
}

// A retried turn_id must not run the model or the engine again: it would
// append the turn's world events a second time. With the same body it gets
// the stored result as JSON; with another body, TURN_ID_CONFLICT (AC-3).
func TestTurnIdempotency(t *testing.T) {
	const bye = "Bye. [[propose:end_conversation]]"
	tests := []struct {
		name, character, text string
		wantStatus            int
		wantCode              string
	}{
		{name: "same body returns the stored result", character: "nell", text: bye, wantStatus: http.StatusOK},
		{name: "another text is a conflict", character: "nell", text: "Hello?",
			wantStatus: http.StatusConflict, wantCode: "TURN_ID_CONFLICT"},
		{name: "another character is a conflict", character: "maren", text: bye,
			wantStatus: http.StatusConflict, wantCode: "TURN_ID_CONFLICT"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, rec, _ := newTurnHarness(t, fakeModel())
			c := h.create()
			h.on(t).stream(c, turnA, "nell", bye)
			calls := len(rec.calls())

			rep := h.on(t).do(http.MethodPost, turnPath(c), c.Token, turnBody(turnA, tc.character, tc.text))
			if rep.status != tc.wantStatus || tc.wantCode != "" && errorCode(t, rep) != tc.wantCode {
				t.Fatalf("resent turn = %d %s, want %d %s", rep.status, rep.body, tc.wantStatus, tc.wantCode)
			}
			if tc.wantStatus == http.StatusOK {
				checkStoredResult(t, rep)
			}
			if got := len(rec.calls()); got != calls {
				t.Errorf("model calls = %d, want %d", got, calls)
			}
			if _, events := h.storedTurn(c, turnA); events != "farewell" {
				t.Errorf("stored events = %q, want one farewell", events)
			}
			var turns int
			h.tx(c, func(tx *sql.Tx) error { return tx.QueryRow(`SELECT count(*) FROM turn`).Scan(&turns) })
			if rows := traceRows(t, h); len(rows) != 1 || turns != 1 {
				t.Errorf("trace rows = %d, stored turns = %d; want 1 and 1", len(rows), turns)
			}
		})
	}
}

// A turn whose end was never saved stays running in the table although
// nothing runs it. Its retry gets the turn back as failed, with the effects
// the engine applied, instead of TURN_IN_PROGRESS forever.
func TestTurnIdempotencyAfterAnAbandonedTurn(t *testing.T) {
	h, rec, _ := newTurnHarness(t, fakeModel())
	c := h.create()
	h.tx(c, func(tx *sql.Tx) error {
		return session.SaveTurn(tx, session.TurnRow{ID: turnA, Seq: 1, CharacterID: "nell", PlayerText: "Hello.",
			Status: "running", Decision: `{"applied":[],"rejected":[]}`})
	})
	rep := h.do(http.MethodPost, turnPath(c), c.Token, turnBody(turnA, "nell", "Hello."))
	var got struct {
		Status string `json:"status"`
	}
	if rep.status != http.StatusOK || json.Unmarshal(rep.body, &got) != nil || got.Status != "failed" {
		t.Errorf("retry of the abandoned turn = %d %s, want 200 with status failed", rep.status, rep.body)
	}
	if n := len(rec.calls()); n != 0 {
		t.Errorf("model calls = %d, want 0", n)
	}
}

func checkStoredResult(t *testing.T, rep reply) {
	t.Helper()
	var got struct {
		TurnID   string        `json:"turn_id"`
		Seq      int           `json:"seq"`
		Status   string        `json:"status"`
		Decision mind.Decision `json:"decision"`
		Speech   string        `json:"speech"`
	}
	if ct := rep.header.Get("Content-Type"); ct != "application/json" || json.Unmarshal(rep.body, &got) != nil {
		t.Fatalf("stored result = %s %s, want a JSON TurnResult", ct, rep.body)
	}
	if got.TurnID != turnA || got.Seq != 1 || got.Status != "done" || got.Speech == "" ||
		len(got.Decision.Applied) != 1 || got.Decision.Applied[0].Type != "end_conversation" {
		t.Errorf("stored result = %+v, want turn 1 done with its farewell and speech", got)
	}
}

// Two requests with one turn_id at the same time: the lock is taken before
// the turn table is read, so exactly one runs and the other is refused.
func TestTurnInProgressSameIDAtOnce(t *testing.T) {
	g := &gate{Client: fakeModel(), entered: make(chan struct{}), release: make(chan struct{})}
	h, rec, _ := newTurnHarness(t, g)
	c := h.create()
	body := turnBody(turnA, "nell", "Good evening.")
	first := make(chan reply, 1)
	go func() { first <- h.send(http.MethodPost, turnPath(c), c.Token, body, nil) }()
	<-g.entered

	rep := h.do(http.MethodPost, turnPath(c), c.Token, body)
	close(g.release)
	if rep.status != http.StatusConflict || errorCode(t, rep) != "TURN_IN_PROGRESS" {
		t.Errorf("same turn_id meanwhile = %d %s, want 409 TURN_IN_PROGRESS", rep.status, rep.body)
	}
	if rep := <-first; rep.status != http.StatusOK {
		t.Fatalf("first turn = %d %s, want 200", rep.status, rep.body)
	}
	if got := len(rec.calls()); got != 2 {
		t.Errorf("model calls = %d, want the 2 of one turn", got)
	}
}

func TestGetTurn(t *testing.T) {
	h, _, _ := newTurnHarness(t, fakeModel())
	c := h.create()
	h.stream(c, turnA, "nell", "Bye. [[propose:end_conversation]]")

	rep := h.do(http.MethodGet, turnPath(c)+"/"+turnA, c.Token, "")
	if rep.status != http.StatusOK {
		t.Fatalf("get turn = %d %s, want 200", rep.status, rep.body)
	}
	checkStoredResult(t, rep)
	if rep := h.do(http.MethodGet, turnPath(c)+"/"+turnB, c.Token, ""); rep.status != http.StatusNotFound ||
		errorCode(t, rep) != "TURN_NOT_FOUND" {
		t.Errorf("unknown turn = %d %s, want 404 TURN_NOT_FOUND", rep.status, rep.body)
	}
	if rep := h.do(http.MethodGet, turnPath(c)+"/"+turnA, "", ""); rep.status != http.StatusUnauthorized {
		t.Errorf("get turn without token = %d, want 401", rep.status)
	}
}

// gate holds the first model call until release is closed, so a test can
// act while a turn is running.
type gate struct {
	llm.Client
	once             sync.Once
	entered, release chan struct{}
}

func (g *gate) Chat(ctx context.Context, req llm.ChatRequest, onDelta func(string)) (llm.ChatResult, error) {
	first := false
	g.once.Do(func() { first = true })
	if first {
		close(g.entered)
		<-g.release
	}
	return g.Client.Chat(ctx, req, onDelta)
}

// A second turn while one runs would load the state before the first one
// saves it and then overwrite it, so it is refused before it starts.
func TestTurnInProgressIsRefused(t *testing.T) {
	g := &gate{Client: fakeModel(), entered: make(chan struct{}), release: make(chan struct{})}
	h, _, _ := newTurnHarness(t, g)
	c := h.create()
	first := make(chan reply, 1)
	go func() {
		first <- h.send(http.MethodPost, turnPath(c), c.Token, turnBody(turnA, "nell", "Good evening."), nil)
	}()
	<-g.entered

	rep := h.do(http.MethodPost, turnPath(c), c.Token, turnBody(turnB, "nell", "Bye. [[propose:end_conversation]]"))
	close(g.release)
	if rep.status != http.StatusConflict || errorCode(t, rep) != "TURN_IN_PROGRESS" {
		t.Errorf("second turn = %d %s, want 409 TURN_IN_PROGRESS", rep.status, rep.body)
	}
	if rep := <-first; rep.status != http.StatusOK {
		t.Fatalf("first turn = %d %s, want 200", rep.status, rep.body)
	}
	var turns int
	h.tx(c, func(tx *sql.Tx) error { return tx.QueryRow(`SELECT count(*) FROM turn`).Scan(&turns) })
	if turns != 1 {
		t.Errorf("stored turns = %d, want 1", turns)
	}
	// The lock is released with the turn.
	h.stream(c, turnC, "nell", "Hello again?")
}

// serve's http.Server sets a ReadTimeout against clients that trickle the
// body. net/http lifts that deadline once the body is read, so a turn that
// streams for longer than the timeout still ends with done.
func TestTurnOutlivesTheServerReadTimeout(t *testing.T) {
	def, err := world.Load(os.DirFS("../../worlddata"))
	if err != nil {
		t.Fatalf("world.Load: %v", err)
	}
	store, err := session.OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	srv := httptest.NewUnstartedServer(api.New(api.Deps{
		Store: store, World: def, Mode: "local", Provider: "fake",
		Mind: mind.New(mind.Deps{World: def, Lore: noLore, Embedder: noLoreEmbedder, LLM: fakeModel(), TraceDB: store.AppDB(),
			Sessions: store}),
	}))
	srv.Config.ReadTimeout = 100 * time.Millisecond
	srv.Start()
	t.Cleanup(func() {
		srv.Close()
		_ = store.Close()
	})
	h := &harness{t: t, srv: srv, store: store, router: contractRouter(t)}
	c := h.create()
	events := h.stream(c, turnA, "nell", "Take your time. [[delay:150]]")
	if names := eventNames(events); names[len(names)-1] != "done" {
		t.Errorf("events = %v, want the turn to end with done", names)
	}
}
