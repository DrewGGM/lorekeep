package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	// ErrQuota means the provider refused the call for quota or rate (HTTP
	// 429). The caller marks the day's budget spent (T-067).
	ErrQuota = errors.New("llm: provider quota exhausted")
	// ErrUnavailable means the provider failed three times in a row with a
	// 5xx, so calls are refused for 60 s without reaching it.
	ErrUnavailable = errors.New("llm: model provider unavailable")
	// errSchemaRefused is a 400 saying the response format is not supported:
	// the model does not take a schema, and the adapter falls back to asking
	// for JSON. A 400 about an invalid schema is a plain error instead.
	errSchemaRefused = errors.New("provider refuses response_format")
	// refusalWords mark a 400 that names the response format as a refusal.
	refusalWords = []string{"not supported", "unsupported", "unknown", "unrecognized"}
)

// Secret is a value that must never reach a log: every fmt verb prints it
// as [redacted].
type Secret string

// Format implements fmt.Formatter.
func (Secret) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, "[redacted]") }

const (
	breakerFailures = 3
	breakerOpenFor  = 60 * time.Second
	ssePrefix       = "data:"
	sseDone         = "[DONE]"
	freeJSONPrompt  = "Reply with only a JSON object that satisfies this JSON Schema, with no other text:\n"
	fence           = "```"
)

// OpenAICompatConfig is where the adapter finds the model. BaseURL ends in
// the API version, such as https://host/v1, and the adapter appends
// /chat/completions. HTTP may be nil, which means http.DefaultClient, and
// must not set a Timeout, which would cut a streamed reply. Now may be nil,
// which means time.Now; the circuit reads it.
type OpenAICompatConfig struct {
	BaseURL, Model string
	APIKey         Secret
	HTTP           *http.Client
	Now            func() time.Time
}

// OpenAICompat is a Client for the streamed chat completions format most
// hosted providers and llama.cpp's server speak (ADR-0005).
type OpenAICompat struct {
	cfg      OpenAICompatConfig
	freeJSON atomic.Bool

	mu        sync.Mutex
	failures  int
	openUntil time.Time
}

// NewOpenAICompat returns the adapter for cfg. It does not contact the
// provider.
func NewOpenAICompat(cfg OpenAICompatConfig) *OpenAICompat {
	if cfg.HTTP == nil {
		cfg.HTTP = http.DefaultClient
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	cfg.BaseURL = strings.TrimSuffix(cfg.BaseURL, "/")
	return &OpenAICompat{cfg: cfg}
}

// Format implements fmt.Formatter: the adapter prints as its model and URL,
// never with the key fmt would otherwise reach through the unexported
// configuration.
func (o *OpenAICompat) Format(f fmt.State, _ rune) {
	where := "an unparsable URL"
	if u, err := url.Parse(o.cfg.BaseURL); err == nil {
		where = u.Redacted()
	}
	_, _ = fmt.Fprintf(f, "openaicompat %s at %s", o.cfg.Model, where)
}

// FreeJSON reports whether the model refused a response format, so schema
// requests now ask for JSON in the prompt and results from this model
// count as arm F0 (ADR-0005).
func (o *OpenAICompat) FreeJSON() bool { return o.freeJSON.Load() }

// Chat implements Client. A schema request the provider refuses for its
// response format is sent once more with the schema in the prompt, and so
// are all later ones.
func (o *OpenAICompat) Chat(ctx context.Context, req ChatRequest, onDelta func(string)) (ChatResult, error) {
	res, err := o.chat(ctx, req, onDelta)
	if errors.Is(err, errSchemaRefused) {
		o.freeJSON.Store(true)
		res, err = o.chat(ctx, req, onDelta)
	}
	if err != nil {
		return ChatResult{}, fmt.Errorf("openaicompat chat %s: %w", o.cfg.Model, err)
	}
	return res, nil
}

func (o *OpenAICompat) chat(ctx context.Context, req ChatRequest, onDelta func(string)) (ChatResult, error) {
	if err := o.admit(); err != nil {
		return ChatResult{}, err
	}
	free := req.Schema != nil && o.freeJSON.Load()
	start := time.Now()
	body, err := o.post(ctx, o.request(req, free))
	if err != nil {
		return ChatResult{}, err
	}
	defer func() { _ = body.Close() }()
	res, err := readSSE(ctx, body, start, onDelta)
	if err == nil && free {
		res.Text = stripFence(res.Text)
	}
	return res, err
}

// admit refuses the call while the circuit is open.
func (o *OpenAICompat) admit() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cfg.Now().Before(o.openUntil) {
		return ErrUnavailable
	}
	return nil
}

// settle counts a reply with status code toward the circuit and reports
// whether it opened it. Only 5xx replies in a row count; the third, and
// each one after the circuit closes again, opens it for 60 s.
func (o *OpenAICompat) settle(code int) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if code < http.StatusInternalServerError {
		o.failures = 0
		return false
	}
	o.failures++
	if o.failures < breakerFailures {
		return false
	}
	o.openUntil = o.cfg.Now().Add(breakerOpenFor)
	return true
}

type compatRequest struct {
	Model         string          `json:"model"`
	Messages      []compatMessage `json:"messages"`
	Stream        bool            `json:"stream"`
	StreamOptions struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options"`
	MaxTokens   int     `json:"max_tokens,omitempty"`
	Temperature float64 `json:"temperature"`
	Seed        int64   `json:"seed"`
	// ReasoningEffort none turns off reasoning before the answer, which
	// both phases skip for latency (architecture section 13).
	ReasoningEffort string        `json:"reasoning_effort"`
	ResponseFormat  *compatFormat `json:"response_format,omitempty"`
}

type compatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type compatFormat struct {
	Type       string `json:"type"`
	JSONSchema struct {
		Name   string          `json:"name"`
		Strict bool            `json:"strict"`
		Schema json.RawMessage `json:"schema"`
	} `json:"json_schema"`
}

func (o *OpenAICompat) request(req ChatRequest, free bool) compatRequest {
	msgs := make([]compatMessage, len(req.Messages))
	for i, m := range req.Messages {
		msgs[i] = compatMessage(m)
	}
	out := compatRequest{
		Model: o.cfg.Model, Messages: msgs, Stream: true,
		MaxTokens: req.MaxTokens, Temperature: req.Temperature, Seed: req.Seed, ReasoningEffort: "none",
	}
	out.StreamOptions.IncludeUsage = true
	switch {
	case req.Schema == nil:
	case free:
		out.Messages = withSchemaPrompt(msgs, req.Schema)
	default:
		out.ResponseFormat = &compatFormat{Type: "json_schema"}
		out.ResponseFormat.JSONSchema.Name = "reply"
		out.ResponseFormat.JSONSchema.Strict = true
		out.ResponseFormat.JSONSchema.Schema = req.Schema
	}
	return out
}

// withSchemaPrompt adds the schema to the first system message, or as one
// ahead of the others when there is none.
func withSchemaPrompt(msgs []compatMessage, schema json.RawMessage) []compatMessage {
	instr := freeJSONPrompt + string(schema)
	if len(msgs) > 0 && msgs[0].Role == "system" {
		msgs[0].Content += "\n\n" + instr
		return msgs
	}
	return append([]compatMessage{{Role: "system", Content: instr}}, msgs...)
}

// stripFence removes the Markdown code fence a model asked for bare JSON
// often wraps it in; whatever is left is validated by the caller.
func stripFence(text string) string {
	body, ok := strings.CutPrefix(strings.TrimSpace(text), fence)
	if !ok {
		return text
	}
	if body, ok = strings.CutSuffix(body, fence); !ok {
		return text
	}
	// The opening line may name the language, as in ```json.
	if tag, rest, ok := strings.Cut(body, "\n"); ok && !strings.ContainsAny(strings.TrimSpace(tag), "{[ ") {
		body = rest
	}
	return strings.TrimSpace(body)
}

// post sends req and returns the body of a successful streamed reply.
func (o *OpenAICompat) post(ctx context.Context, req compatRequest) (io.ReadCloser, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, o.cfg.BaseURL+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Accept", "text/event-stream")
	if o.cfg.APIKey != "" {
		hreq.Header.Set("Authorization", "Bearer "+string(o.cfg.APIKey))
	}
	resp, err := o.cfg.HTTP.Do(hreq)
	if err != nil {
		return nil, err
	}
	opened := o.settle(resp.StatusCode)
	if resp.StatusCode == http.StatusOK {
		return resp.Body, nil
	}
	defer func() { _ = resp.Body.Close() }()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	return nil, statusErr(resp.StatusCode, bytes.TrimSpace(msg), req.ResponseFormat != nil, opened)
}

func statusErr(code int, msg []byte, withFormat, opened bool) error {
	err := fmt.Errorf("HTTP %d: %s", code, msg)
	var kind error
	switch {
	case code == http.StatusTooManyRequests:
		kind = ErrQuota
	case opened:
		kind = ErrUnavailable
	case code == http.StatusBadRequest && withFormat && refusesFormat(msg):
		kind = errSchemaRefused
	default:
		return err
	}
	return fmt.Errorf("%w: %w", kind, err)
}

// refusesFormat reports whether a 400 body says the response format is not
// supported, as opposed to rejecting the schema sent with it.
func refusesFormat(msg []byte) bool {
	m := strings.ToLower(string(msg))
	if !strings.Contains(m, "response_format") && !strings.Contains(m, "json_schema") || strings.Contains(m, "invalid schema") {
		return false
	}
	for _, w := range refusalWords {
		if strings.Contains(m, w) {
			return true
		}
	}
	return false
}

// compatChunk is one event of the stream. With include_usage the provider
// sends the token counts in a last event whose choices are empty.
type compatChunk struct {
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// readSSE reads the event stream up to its [DONE] event. Lines that are not
// data, such as comments some providers send to keep the connection up,
// are skipped.
func readSSE(ctx context.Context, body io.Reader, start time.Time, onDelta func(string)) (ChatResult, error) {
	st := sseState{start: start, onDelta: onDelta}
	sc := bufio.NewScanner(body)
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), ssePrefix)
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "" {
			continue
		}
		if data == sseDone {
			st.res.Text = st.text.String()
			st.res.Total = time.Since(start)
			return st.res, nil
		}
		var chunk compatChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return ChatResult{}, fmt.Errorf("stream event: %w", err)
		}
		if chunk.Error != nil {
			return ChatResult{}, fmt.Errorf("stream error: %s", chunk.Error.Message)
		}
		st.add(chunk)
	}
	return ChatResult{}, streamErr(ctx, sc.Err())
}

// sseState is the reply read so far.
type sseState struct {
	start   time.Time
	onDelta func(string)
	text    strings.Builder
	res     ChatResult
}

func (st *sseState) add(chunk compatChunk) {
	if chunk.Model != "" {
		st.res.Model = chunk.Model
	}
	if chunk.Usage != nil {
		st.res.PromptTokens, st.res.CompletionTokens = chunk.Usage.PromptTokens, chunk.Usage.CompletionTokens
	}
	for _, c := range chunk.Choices {
		if c.Delta.Content == "" {
			continue
		}
		if st.text.Len() == 0 {
			st.res.TTFT = time.Since(st.start)
		}
		st.text.WriteString(c.Delta.Content)
		if st.onDelta != nil {
			st.onDelta(c.Delta.Content)
		}
	}
}
