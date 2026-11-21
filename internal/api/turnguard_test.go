//go:build integration

package api_test

import (
	"context"
	"database/sql"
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
			h.on(t).stream(c, turnA, "maren", tc.text)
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
// append the turn's world events a second time.
func TestTurnIDReuseIsRefused(t *testing.T) {
	h, rec, _ := newTurnHarness(t, fakeModel())
	c := h.create()
	h.stream(c, turnA, "maren", "Bye. [[propose:end_conversation]]")
	calls := len(rec.calls())

	rep := h.do(http.MethodPost, turnPath(c), c.Token, turnBody(turnA, "maren", "Bye. [[propose:end_conversation]]"))
	if rep.status != http.StatusConflict || errorCode(t, rep) != "TURN_ID_CONFLICT" {
		t.Fatalf("resent turn = %d %s, want 409 TURN_ID_CONFLICT", rep.status, rep.body)
	}
	if got := len(rec.calls()); got != calls {
		t.Errorf("model calls = %d, want %d", got, calls)
	}
	if _, events := h.storedTurn(c, turnA); events != "farewell" {
		t.Errorf("stored events = %q, want one farewell", events)
	}
	if rows := traceRows(t, h); len(rows) != 1 {
		t.Errorf("trace rows = %d, want 1", len(rows))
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
		first <- h.send(http.MethodPost, turnPath(c), c.Token, turnBody(turnA, "maren", "Good evening."), nil)
	}()
	<-g.entered

	rep := h.do(http.MethodPost, turnPath(c), c.Token, turnBody(turnB, "maren", "Bye. [[propose:end_conversation]]"))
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
	h.stream(c, turnC, "maren", "Hello again?")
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
		Mind: mind.New(mind.Deps{World: def, LLM: fakeModel(), TraceDB: store.AppDB()}),
	}))
	srv.Config.ReadTimeout = 100 * time.Millisecond
	srv.Start()
	t.Cleanup(func() {
		srv.Close()
		_ = store.Close()
	})
	h := &harness{t: t, srv: srv, store: store, router: contractRouter(t)}
	c := h.create()
	events := h.stream(c, turnA, "maren", "Take your time. [[delay:150]]")
	if names := eventNames(events); names[len(names)-1] != "done" {
		t.Errorf("events = %v, want the turn to end with done", names)
	}
}
