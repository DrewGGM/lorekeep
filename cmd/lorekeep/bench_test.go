package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"lorekeep/internal/llm"
)

// fakeSet is one context whose lines drive the fake model through its
// propose tags.
func fakeSet(prompts ...benchPrompt) *benchSet {
	return &benchSet{
		Version:      "test",
		Instructions: benchInstructions{Shared: "Play.", Decision: "Decide.", Speech: "Speak."},
		Contexts: []benchContext{{
			ID: "maren", Name: "Maren Ostry", Trade: "cordwright", Persona: "Terse.",
			Place: "relay_hall", Exits: []string{"causeway_head"},
			Scene:   "Place: Relay Hall (relay_hall).\nExits: Tonguehead (causeway_head).",
			Prompts: prompts,
		}},
	}
}

func fakeChat(ctx context.Context, req llm.ChatRequest) (llm.ChatResult, llm.OllamaStats, error) {
	res, err := llm.NewFake(llm.DefaultFakeScript()).Chat(ctx, req, nil)
	return res, llm.OllamaStats{PromptEval: 5 * time.Millisecond, Eval: time.Second}, err
}

func TestBenchValidityWithTheFake(t *testing.T) {
	tests := []struct {
		name            string
		prompt          benchPrompt
		schema, meaning bool
	}{
		{name: "asked-for farewell is valid", schema: true, meaning: true,
			prompt: benchPrompt{Text: "Bye. [[propose:end_conversation]]", Expect: "end_conversation"}},
		{name: "no action where none is asked is valid", schema: true, meaning: true,
			prompt: benchPrompt{Text: "Hello."}},
		{name: "move to an exit is valid", schema: true, meaning: true,
			prompt: benchPrompt{Text: "Come. [[propose:move_to:causeway_head]]", Expect: "move_to:causeway_head"}},
		{name: "another action than the one asked fails meaning only", schema: true, meaning: false,
			prompt: benchPrompt{Text: "Come. [[propose:end_conversation]]", Expect: "move_to:causeway_head"}},
		{name: "no action where one is asked fails meaning only", schema: true, meaning: false,
			prompt: benchPrompt{Text: "Come with me.", Expect: "move_to:causeway_head"}},
		{name: "invented action fails meaning only", schema: true, meaning: false,
			prompt: benchPrompt{Text: "Hello. [[propose:end_conversation]]"}},
		{name: "a commitment and a trust step are applied, not asked for", schema: true, meaning: false,
			prompt: benchPrompt{Text: "Meet me later. [[propose:commit_to:causeway_head:2]] [[propose:adjust_trust:player:5]]"}},
		{name: "place outside the schema fails both", schema: false, meaning: false,
			prompt: benchPrompt{Text: "[[propose:move_to:nowhere]]", Expect: "move_to:causeway_head"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := runBench(context.Background(), fakeChat, fakeSet(tc.prompt))
			if err != nil {
				t.Fatalf("runBench: %v", err)
			}
			if r := rows[0]; r.SchemaValid != tc.schema || r.SemanticValid != tc.meaning {
				t.Errorf("decision %s: schema valid %t, semantically valid %t; want %t, %t",
					r.Decision, r.SchemaValid, r.SemanticValid, tc.schema, tc.meaning)
			}
		})
	}
}

func TestBenchRowCarriesSpeechAfterTheDecision(t *testing.T) {
	rows, err := runBench(context.Background(), fakeChat, fakeSet(benchPrompt{Text: "Hello."}))
	if err != nil {
		t.Fatalf("runBench: %v", err)
	}
	r := rows[0]
	if r.Speech == "" || r.SpeechTokens <= 0 || r.SpeechPromptEvalMs != 5 || r.DecisionPromptTokens <= 0 {
		t.Errorf("row = %+v, want speech text and tokens, 5 ms speech prompt evaluation, decision tokens", r)
	}
	if r.DecisionPromptChars <= len("Play.") {
		t.Errorf("decision prompt chars = %d, want the whole assembled prompt", r.DecisionPromptChars)
	}
}

func TestBenchSummary(t *testing.T) {
	rows := make([]benchRow, 20)
	for i := range rows {
		rows[i] = benchRow{
			SchemaValid: i != 0, SemanticValid: i >= 4,
			DecisionTTFTMs: int64(i + 1), DecisionTotalMs: int64(100 * (i + 1)), SpeechTTFTMs: 10,
			DecisionPromptEvalMs: 400, SpeechPromptEvalMs: 20,
			DecisionPromptChars: 400, DecisionPromptTokens: 100, SpeechTokens: 30, SpeechEvalMs: 1000,
		}
	}
	got := summarize(rows)
	want := benchSummary{
		Prompts: 20, SchemaValid: 0.95, SemanticValid: 0.8,
		DecisionTTFTP95Ms: 19, DecisionTotalP50Ms: 1000, DecisionTotalP95Ms: 1900, SpeechTTFTP95Ms: 10,
		SpeechTokensPerSec: 30, DecisionPromptEvalP50Ms: 400, SpeechPromptEvalP50Ms: 20, CharsPerToken: 4,
	}
	if got != want {
		t.Errorf("summary = %+v\nwant      %+v", got, want)
	}
}

func TestBenchThresholds(t *testing.T) {
	pass := benchSummary{
		SchemaValid: 0.99, SemanticValid: 0.9, DecisionTotalP95Ms: 1800, SpeechTokensPerSec: 25, PeakVRAMGB: 7.5,
	}
	tests := []struct {
		name   string
		change func(*benchSummary)
		want   string
	}{
		{name: "every value on its threshold passes", change: func(*benchSummary) {}},
		{name: "schema validity below 99 %", change: func(s *benchSummary) { s.SchemaValid = 0.98 }, want: "schema"},
		{name: "semantic validity below 90 %", change: func(s *benchSummary) { s.SemanticValid = 0.89 }, want: "semantic"},
		{name: "decision p95 above 1.8 s", change: func(s *benchSummary) { s.DecisionTotalP95Ms = 1801 }, want: "decision p95"},
		{name: "speech below 25 tokens/s", change: func(s *benchSummary) { s.SpeechTokensPerSec = 24.9 }, want: "tokens/s"},
		{name: "VRAM peak above 7.5 GB", change: func(s *benchSummary) { s.PeakVRAMGB = 7.51 }, want: "VRAM"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := pass
			tc.change(&s)
			got := s.failures()
			if tc.want == "" && len(got) != 0 || tc.want != "" && (len(got) != 1 || !strings.Contains(got[0], tc.want)) {
				t.Errorf("failures = %q, want %s", got, map[bool]string{true: "none", false: "one about " + tc.want}[tc.want == ""])
			}
		})
	}
}

func TestBenchPromptsFileLoads(t *testing.T) {
	set, err := loadBenchSet(os.DirFS("../.."))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(set.cases()); len(set.Contexts) != 6 || n != 60 {
		t.Errorf("%d contexts and %d prompts, want 6 and 60", len(set.Contexts), n)
	}
}

func TestBenchSchemaChecksIntegerBounds(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","required":["n"],"properties":{"n":{"type":"integer","minimum":-10,"maximum":10}}}`)
	for doc, want := range map[string]bool{
		`{"n": 10}`: true, `{"n": -10}`: true, `{"n": 11}`: false, `{"n": -11}`: false, `{"n": 1.5}`: false, `{"n": 10.0}`: false, `{"n": "1"}`: false,
	} {
		if _, ok, err := readDecision(schema, doc); err != nil || ok != want {
			t.Errorf("readDecision(%s) = %v, %v; want %v", doc, ok, err, want)
		}
	}
}
