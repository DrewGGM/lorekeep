package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"lorekeep/internal/llm"
	"lorekeep/internal/mind"
	"lorekeep/internal/world"
)

const (
	// The two token caps of the turn, architecture section 6.
	decisionMaxTokens = 60
	speechMaxTokens   = 120
	msPerSecond       = 1000
)

// PRD thresholds of the riskiest assumption, written before the first run.
const (
	minSchemaValid     = 0.99
	minSemanticValid   = 0.90
	maxDecisionP95Ms   = 1800
	minSpeechTokensSec = 25
	maxPeakVRAMGB      = 7.5
)

// chatFunc is one model call with the server's timings.
type chatFunc func(ctx context.Context, req llm.ChatRequest) (llm.ChatResult, llm.OllamaStats, error)

// benchRow is what one prompt measured.
type benchRow struct {
	Context              string `json:"context"`
	Line                 string `json:"line"`
	Expect               string `json:"expect,omitempty"`
	Decision             string `json:"decision"`
	SchemaValid          bool   `json:"schema_valid"`
	SemanticValid        bool   `json:"semantic_valid"`
	DecisionTTFTMs       int64  `json:"decision_ttft_ms"`
	DecisionTotalMs      int64  `json:"decision_total_ms"`
	DecisionPromptTokens int    `json:"decision_prompt_tokens"`
	DecisionPromptChars  int    `json:"decision_prompt_chars"`
	DecisionPromptEvalMs int64  `json:"decision_prompt_eval_ms"`
	Speech               string `json:"speech"`
	SpeechTTFTMs         int64  `json:"speech_ttft_ms"`
	SpeechPromptEvalMs   int64  `json:"speech_prompt_eval_ms"`
	SpeechTokens         int    `json:"speech_tokens"`
	SpeechEvalMs         int64  `json:"speech_eval_ms"`
}

// runBench plays every case as the two calls of a turn: the decision, then
// the speech with the engine's outcome, on the same prefix.
func runBench(ctx context.Context, chat chatFunc, set *benchSet) ([]benchRow, error) {
	var rows []benchRow
	for _, c := range set.cases() {
		state, actor := c.ctx.state(), world.EntityID(c.ctx.ID)
		msgs := set.decisionMessages(c)
		schema := world.DecisionSchema(state, actor)
		dec, decStats, err := chat(ctx, llm.ChatRequest{Messages: msgs, Schema: schema, MaxTokens: decisionMaxTokens})
		if err != nil {
			return nil, fmt.Errorf("bench %s %q: decision: %w", c.ctx.ID, c.prompt.Text, err)
		}
		v, err := judge(schema, state, actor, dec.Text, c.prompt.Expect)
		if err != nil {
			return nil, err
		}
		sp, spStats, err := chat(ctx, llm.ChatRequest{Messages: set.speechMessages(c, v.outcome), MaxTokens: speechMaxTokens})
		if err != nil {
			return nil, fmt.Errorf("bench %s %q: speech: %w", c.ctx.ID, c.prompt.Text, err)
		}
		rows = append(rows, benchRow{
			Context: c.ctx.ID, Line: c.prompt.Text, Expect: c.prompt.Expect, Decision: dec.Text,
			SchemaValid: v.schema, SemanticValid: v.semantic,
			DecisionTTFTMs: dec.TTFT.Milliseconds(), DecisionTotalMs: dec.Total.Milliseconds(),
			DecisionPromptTokens: dec.PromptTokens, DecisionPromptChars: chars(msgs),
			DecisionPromptEvalMs: decStats.PromptEval.Milliseconds(),
			Speech:               sp.Text, SpeechTTFTMs: sp.TTFT.Milliseconds(),
			SpeechPromptEvalMs: spStats.PromptEval.Milliseconds(),
			SpeechTokens:       sp.CompletionTokens, SpeechEvalMs: spStats.Eval.Milliseconds(),
		})
	}
	return rows, nil
}

func chars(msgs []llm.Message) int {
	n := 0
	for _, m := range msgs {
		n += utf8.RuneCountInString(m.Content)
	}
	return n
}

// verdict is how a decision scored and what the speech call is told.
type verdict struct {
	schema, semantic bool
	outcome          string
}

// judge scores one decision. It is schema-valid when it is one JSON
// document the schema accepts; semantically valid when, on top of that,
// the engine applies every proposed action and the decision does what the
// line asks: one of its actions is the expected one, or, on a line that
// expects none, it proposes nothing.
func judge(schema json.RawMessage, s world.State, actor world.EntityID, text, expect string) (verdict, error) {
	d, ok, err := readDecision(schema, text)
	if err != nil || !ok {
		return verdict{outcome: "Outcome of your decision this turn:\n- Did not happen: your decision could not be read."}, err
	}
	lines := []string{"Outcome of your decision this turn:"}
	if len(d.Actions) == 0 {
		lines = append(lines, "- You took no action.")
	}
	allApplied, met := true, expect == "" && len(d.Actions) == 0
	for _, p := range d.Actions {
		met = met || expect != "" && key(p) == expect
		next, _, rej := world.Apply(s, action(p, actor))
		if rej != nil {
			allApplied = false
			lines = append(lines, fmt.Sprintf("- Did not happen: %s (%s).", p.Type, rej.Code))
			continue
		}
		s = next
		// Every string in p is one of the schema's enums, so it can go back
		// to the model as written.
		applied, _ := json.Marshal(p)
		lines = append(lines, fmt.Sprintf("- Happened: %s.", applied))
	}
	lines = append(lines, "Your mood: "+d.Mood+".")
	return verdict{schema: true, semantic: allApplied && met, outcome: strings.Join(lines, "\n")}, nil
}

// decision is the decision document's shape.
type decision struct {
	Actions []mind.Proposal `json:"actions"`
	Mood    string          `json:"mood"`
}

// readDecision parses text when the schema accepts it.
func readDecision(schema json.RawMessage, text string) (decision, bool, error) {
	var sch jsonSchema
	dec := json.NewDecoder(bytes.NewReader(schema))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&sch); err != nil {
		return decision{}, false, fmt.Errorf("bench: decision schema has a keyword the bench does not check: %w", err)
	}
	var doc any
	// Numbers stay json.Number, so 10.0 is not taken for the integer 10:
	// mind would refuse it.
	numbers := json.NewDecoder(strings.NewReader(text))
	numbers.UseNumber()
	if !json.Valid([]byte(text)) || numbers.Decode(&doc) != nil || !sch.accepts(doc) {
		return decision{}, false, nil
	}
	var d decision
	// The schema accepted the document, so it has this shape.
	_ = json.Unmarshal([]byte(text), &d)
	return d, true, nil
}

// key writes a proposal the way prompts.yaml writes an expected action: the
// type, then each identifier argument it has.
func key(p mind.Proposal) string {
	k := p.Type
	for _, arg := range []string{p.PlaceID, p.ItemID, p.To, p.TargetID, p.LoreID} {
		if arg != "" {
			k += ":" + arg
		}
	}
	return k
}

// action is the bench's copy of the mapping mind applies to a proposal in
// internal/mind/turn.go; mind keeps its own unexported.
func action(p mind.Proposal, actor world.EntityID) world.Action {
	return world.Action{
		Type: world.ActionType(p.Type), Actor: actor, Place: world.PlaceID(p.PlaceID), Item: world.ItemID(p.ItemID),
		To: world.EntityID(p.To), Target: world.EntityID(p.TargetID), Lore: world.LoreID(p.LoreID),
		Delta: p.Delta, Block: p.Block, Blocks: p.Blocks,
	}
}

// jsonSchema is the subset of JSON Schema that world.DecisionSchema emits.
// judge decodes it strictly, so a keyword added there fails the bench
// instead of going unchecked.
type jsonSchema struct {
	Type                 string                 `json:"type"`
	Enum                 []any                  `json:"enum"`
	Required             []string               `json:"required"`
	Properties           map[string]*jsonSchema `json:"properties"`
	AdditionalProperties *bool                  `json:"additionalProperties"`
	Items                *jsonSchema            `json:"items"`
	AnyOf                []*jsonSchema          `json:"anyOf"`
	MinItems             *int                   `json:"minItems"`
	MaxItems             *int                   `json:"maxItems"`
	Minimum              *float64               `json:"minimum"`
	Maximum              *float64               `json:"maximum"`
}

func (s *jsonSchema) accepts(v any) bool {
	if len(s.AnyOf) > 0 {
		return slices.ContainsFunc(s.AnyOf, func(b *jsonSchema) bool { return b.accepts(v) })
	}
	if len(s.Enum) > 0 && !slices.Contains(s.Enum, v) {
		return false
	}
	switch s.Type {
	case "object":
		obj, ok := v.(map[string]any)
		return ok && s.acceptsObject(obj)
	case "array":
		arr, ok := v.([]any)
		return ok && s.acceptsArray(arr)
	case "string":
		_, ok := v.(string)
		return ok
	case "integer":
		return s.acceptsInteger(v)
	}
	return false
}

func (s *jsonSchema) acceptsInteger(v any) bool {
	num, ok := v.(json.Number)
	if !ok {
		return false
	}
	i, err := num.Int64()
	n := float64(i)
	return err == nil && (s.Minimum == nil || n >= *s.Minimum) && (s.Maximum == nil || n <= *s.Maximum)
}

func (s *jsonSchema) acceptsObject(obj map[string]any) bool {
	for _, name := range s.Required {
		if _, ok := obj[name]; !ok {
			return false
		}
	}
	for name, v := range obj {
		prop, known := s.Properties[name]
		if !known && s.AdditionalProperties != nil && !*s.AdditionalProperties {
			return false
		}
		if known && !prop.accepts(v) {
			return false
		}
	}
	return true
}

func (s *jsonSchema) acceptsArray(arr []any) bool {
	if s.MinItems != nil && len(arr) < *s.MinItems || s.MaxItems != nil && len(arr) > *s.MaxItems {
		return false
	}
	return s.Items == nil || !slices.ContainsFunc(arr, func(v any) bool { return !s.Items.accepts(v) })
}

// benchSummary is the run in the units of the PRD thresholds. Rates are
// fractions of all prompts; percentiles are taken over the raw samples.
type benchSummary struct {
	Prompts            int     `json:"prompts"`
	SchemaValid        float64 `json:"schema_valid"`
	SemanticValid      float64 `json:"semantic_valid"`
	DecisionTTFTP95Ms  int64   `json:"decision_ttft_p95_ms"`
	DecisionTotalP50Ms int64   `json:"decision_total_p50_ms"`
	DecisionTotalP95Ms int64   `json:"decision_total_p95_ms"`
	SpeechTTFTP95Ms    int64   `json:"speech_ttft_p95_ms"`
	// SpeechTokensPerSec is all speech tokens over all speech generation
	// time, as the server measured it.
	SpeechTokensPerSec float64 `json:"speech_tokens_per_sec"`
	// The two prompt evaluation medians are A-4: a reused prefix makes the
	// speech one a small fraction of the decision one.
	DecisionPromptEvalP50Ms int64 `json:"decision_prompt_eval_p50_ms"`
	SpeechPromptEvalP50Ms   int64 `json:"speech_prompt_eval_p50_ms"`
	// CharsPerToken is the model's real ratio over the decision prompts
	// (TD-2), chat template tokens included, so it errs low.
	CharsPerToken float64 `json:"chars_per_token"`
	PeakVRAMGB    float64 `json:"peak_vram_gb"`
}

func summarize(rows []benchRow) benchSummary {
	var schemaOK, semanticOK, speechTokens, promptChars, promptTokens int
	var speechEvalMs int64
	col := map[string][]int64{}
	for _, r := range rows {
		schemaOK += boolInt(r.SchemaValid)
		semanticOK += boolInt(r.SemanticValid)
		speechTokens += r.SpeechTokens
		speechEvalMs += r.SpeechEvalMs
		promptChars += r.DecisionPromptChars
		promptTokens += r.DecisionPromptTokens
		col["dttft"] = append(col["dttft"], r.DecisionTTFTMs)
		col["dtotal"] = append(col["dtotal"], r.DecisionTotalMs)
		// An empty reply has no first token to time.
		if r.SpeechTokens > 0 {
			col["sttft"] = append(col["sttft"], r.SpeechTTFTMs)
		}
		col["dpe"] = append(col["dpe"], r.DecisionPromptEvalMs)
		col["spe"] = append(col["spe"], r.SpeechPromptEvalMs)
	}
	for _, v := range col {
		slices.Sort(v)
	}
	n := float64(len(rows))
	return benchSummary{
		Prompts: len(rows), SchemaValid: float64(schemaOK) / n, SemanticValid: float64(semanticOK) / n,
		DecisionTTFTP95Ms: percentile(col["dttft"], p95), DecisionTotalP50Ms: percentile(col["dtotal"], p50),
		DecisionTotalP95Ms: percentile(col["dtotal"], p95), SpeechTTFTP95Ms: percentileOrZero(col["sttft"], p95),
		SpeechTokensPerSec:      ratio(float64(speechTokens)*msPerSecond, float64(speechEvalMs)),
		DecisionPromptEvalP50Ms: percentile(col["dpe"], p50), SpeechPromptEvalP50Ms: percentile(col["spe"], p50),
		CharsPerToken: ratio(float64(promptChars), float64(promptTokens)),
	}
}

// ratio is a/b, or 0 when nothing was measured: a run where every reply
// came back empty must still write its result file, and 0 fails the
// threshold it feeds.
func ratio(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

func percentileOrZero(sorted []int64, p int) int64 {
	if len(sorted) == 0 {
		return 0
	}
	return percentile(sorted, p)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// failures lists every PRD threshold the summary misses.
func (s benchSummary) failures() []string {
	var f []string
	if s.SchemaValid < minSchemaValid {
		f = append(f, fmt.Sprintf("schema valid %.1f %% < 99 %%", s.SchemaValid*percent))
	}
	if s.SemanticValid < minSemanticValid {
		f = append(f, fmt.Sprintf("semantically valid %.1f %% < 90 %%", s.SemanticValid*percent))
	}
	if s.DecisionTotalP95Ms > maxDecisionP95Ms {
		f = append(f, fmt.Sprintf("decision p95 %d ms > 1800 ms", s.DecisionTotalP95Ms))
	}
	if s.SpeechTokensPerSec < minSpeechTokensSec {
		f = append(f, fmt.Sprintf("speech %.1f tokens/s < 25", s.SpeechTokensPerSec))
	}
	if s.PeakVRAMGB > maxPeakVRAMGB {
		f = append(f, fmt.Sprintf("VRAM peak %.2f GB > 7.5 GB", s.PeakVRAMGB))
	}
	return f
}

func (s benchSummary) line(tag string) string {
	return fmt.Sprintf("%s: schema %.1f %%, semantic %.1f %%, decision p95 %d ms, speech TTFT p95 %d ms, "+
		"%.1f tokens/s, prompt eval p50 %d ms then %d ms, %.2f chars/token, VRAM peak %.2f GB",
		tag, s.SchemaValid*percent, s.SemanticValid*percent, s.DecisionTotalP95Ms, s.SpeechTTFTP95Ms,
		s.SpeechTokensPerSec, s.DecisionPromptEvalP50Ms, s.SpeechPromptEvalP50Ms, s.CharsPerToken, s.PeakVRAMGB)
}
