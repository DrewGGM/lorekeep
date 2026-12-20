//go:build integration

package api_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"lorekeep/internal/mind"
)

// traceColumns are the columns of the trace table in architecture section 7,
// plus created_at, which trace stats filters on.
var traceColumns = []string{
	"session_id", "turn_id", "seq", "created_at", "model", "arm", "prompt_version",
	"t_guard_ms", "t_embed_ms", "t_retrieve_ms", "t_decide_ms", "t_engine_ms", "t_ttft_ms", "t_speak_ms", "t_total_ms",
	"prompt_tokens_decide", "prompt_tokens_speak", "completion_tokens_decide", "completion_tokens_speak",
	"proposals", "rejections", "retrieved_memory_ids", "retrieved_lore_ids", "guard_incidents", "status", "filler",
}

const turnC = "9e8d7c6b-5a4f-4e3d-8c2b-1a0f9e8d7c6b"

func TestTraceComplete(t *testing.T) {
	h, _, _ := newTurnHarness(t, fakeModel())
	c := h.create()
	h.stream(c, turnA, "nell", "Good evening.")
	h.stream(c, turnB, "nell", "Goodbye, then. [[propose:end_conversation]]")
	h.stream(c, turnC, "nell", "Show me the lighthouse. [[propose:move_to:lighthouse]]")

	rows := traceRows(t, h)
	if len(rows) != 3 {
		t.Fatalf("trace rows = %d, want 3", len(rows))
	}
	wantProposals := []int64{0, 1, 1}
	wantRejections := []string{"[]", "[]", `["UNKNOWN_ENTITY"]`}
	for i, row := range rows {
		for col, v := range row {
			if v == nil {
				t.Errorf("row %d: %s is NULL", i+1, col)
			}
		}
		assertTraceRow(t, row, i+1, c.SessionID)
		if row["proposals"] != wantProposals[i] || row["rejections"] != wantRejections[i] {
			t.Errorf("row %d: proposals %v rejections %v, want %d %s",
				i+1, row["proposals"], row["rejections"], wantProposals[i], wantRejections[i])
		}
	}
}

func assertTraceRow(t *testing.T, row map[string]any, seq int, sessionID string) {
	t.Helper()
	want := map[string]any{
		"seq": int64(seq), "session_id": sessionID, "status": "done", "model": "fake", "prompt_version": mind.PromptVersion,
	}
	for col, v := range want {
		if row[col] != v {
			t.Errorf("row %d: %s = %v, want %v", seq, col, row[col], v)
		}
	}
	var arm map[string]string
	if s, _ := row["arm"].(string); json.Unmarshal([]byte(s), &arm) != nil || arm["memory"] == "" {
		t.Errorf("row %d: arm = %v, want a JSON arm", seq, row["arm"])
	}
	for _, col := range []string{"prompt_tokens_decide", "prompt_tokens_speak", "completion_tokens_decide", "completion_tokens_speak"} {
		if n, _ := row[col].(int64); n <= 0 {
			t.Errorf("row %d: %s = %v, want > 0", seq, col, row[col])
		}
	}
	total, _ := row["t_total_ms"].(int64)
	if ttft, _ := row["t_ttft_ms"].(int64); total < ttft {
		t.Errorf("row %d: t_total_ms %d < t_ttft_ms %d", seq, total, ttft)
	}
}

// traceRows reads every trace row by column name, in turn order, and fails
// unless the table has exactly the columns of traceColumns.
func traceRows(t *testing.T, h *harness) []map[string]any {
	t.Helper()
	rows, err := h.store.AppDB().QueryContext(context.Background(), `SELECT * FROM trace ORDER BY seq`)
	if err != nil {
		t.Fatalf("query trace: %v", err)
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatalf("trace columns: %v", err)
	}
	if !slices.Equal(cols, traceColumns) {
		t.Fatalf("trace columns = %v, want %v", cols, traceColumns)
	}
	var out []map[string]any
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatalf("scan trace: %v", err)
		}
		row := map[string]any{}
		for i, col := range cols {
			row[col] = vals[i]
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read trace: %v", err)
	}
	return out
}

// The fake waits [[delay]] before each of the two calls, so every timed
// stage has a known lower bound.
func TestTraceTimesTheTurnStages(t *testing.T) {
	h, _, _ := newTurnHarness(t, fakeModel())
	c := h.create()
	h.stream(c, turnA, "nell", "Take your time. [[delay:30]]")
	rows := traceRows(t, h)
	if len(rows) != 1 {
		t.Fatalf("trace rows = %d, want 1", len(rows))
	}
	least := map[string]int64{"t_decide_ms": 30, "t_ttft_ms": 60, "t_speak_ms": 30, "t_total_ms": 60}
	for col, floor := range least {
		if ms, _ := rows[0][col].(int64); ms < floor {
			t.Errorf("%s = %v, want at least %d", col, rows[0][col], floor)
		}
	}
}

// A turn that fails after the presence check still leaves its trace row.
func TestTraceRecordsFailedTurn(t *testing.T) {
	h, _, _ := newTurnHarness(t, failingSpeech{fakeModel()})
	c := h.create()
	h.stream(c, turnA, "nell", "Good evening.")
	rows := traceRows(t, h)
	if len(rows) != 1 || rows[0]["status"] != "failed" {
		t.Fatalf("trace rows = %v, want one with status failed", rows)
	}
}
