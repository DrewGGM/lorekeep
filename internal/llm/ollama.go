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
	"strings"
	"time"
)

// maxErrorBody bounds how much of a failed reply is quoted in the error.
const maxErrorBody = 512

// OllamaConfig is where the adapter finds the model. HTTP may be nil, which
// means http.DefaultClient; it must not set a Timeout, which would cut a
// streamed reply.
type OllamaConfig struct {
	BaseURL, Model string
	NumCtx         int
	HTTP           *http.Client
}

// OllamaStats is what Ollama reports about a call beyond ChatResult. The
// bench reads it: PromptEval shows whether the speech call reused the
// decision call's prefix (A-4), Eval gives the generation speed.
type OllamaStats struct {
	PromptEval time.Duration
	Eval       time.Duration
}

// Ollama is a Client for the native chat API of an Ollama server.
type Ollama struct {
	cfg OllamaConfig
}

// NewOllama returns the adapter for cfg. It does not contact the server.
func NewOllama(cfg OllamaConfig) *Ollama {
	if cfg.HTTP == nil {
		cfg.HTTP = http.DefaultClient
	}
	return &Ollama{cfg: cfg}
}

type ollamaRequest struct {
	Model    string          `json:"model"`
	Messages []ollamaMessage `json:"messages"`
	Format   json.RawMessage `json:"format,omitempty"`
	Stream   bool            `json:"stream"`
	// Think false turns off Qwen3's reasoning before the answer, which both
	// phases skip for latency (architecture section 13).
	Think   bool          `json:"think"`
	Options ollamaOptions `json:"options"`
}

type ollamaMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ollamaOptions struct {
	NumCtx      int     `json:"num_ctx,omitempty"`
	NumPredict  int     `json:"num_predict,omitempty"`
	Seed        int64   `json:"seed"`
	Temperature float64 `json:"temperature"`
}

// ollamaChunk is one line of the stream; the counters and durations, in
// nanoseconds, come only on the last line, the one with Done set.
type ollamaChunk struct {
	Model              string        `json:"model"`
	Message            ollamaMessage `json:"message"`
	Done               bool          `json:"done"`
	Error              string        `json:"error"`
	PromptEvalCount    int           `json:"prompt_eval_count"`
	PromptEvalDuration int64         `json:"prompt_eval_duration"`
	EvalCount          int           `json:"eval_count"`
	EvalDuration       int64         `json:"eval_duration"`
}

// Chat implements Client.
func (o *Ollama) Chat(ctx context.Context, req ChatRequest, onDelta func(string)) (ChatResult, error) {
	res, _, err := o.ChatStats(ctx, req, onDelta)
	return res, err
}

// ChatStats is Chat that also returns the server's timings. TTFT and Total
// are measured here, from sending the request to the first fragment and to
// the last line of the stream; the token counts are the server's.
func (o *Ollama) ChatStats(ctx context.Context, req ChatRequest, onDelta func(string)) (ChatResult, OllamaStats, error) {
	res, stats, err := o.stream(ctx, req, onDelta)
	if err != nil {
		return ChatResult{}, OllamaStats{}, fmt.Errorf("ollama chat %s: %w", o.cfg.Model, err)
	}
	return res, stats, nil
}

func (o *Ollama) stream(ctx context.Context, req ChatRequest, onDelta func(string)) (ChatResult, OllamaStats, error) {
	start := time.Now()
	body, err := o.post(ctx, req)
	if err != nil {
		return ChatResult{}, OllamaStats{}, err
	}
	defer func() { _ = body.Close() }()
	var (
		sb  strings.Builder
		res ChatResult
	)
	sc := bufio.NewScanner(body)
	for sc.Scan() {
		var chunk ollamaChunk
		if err := json.Unmarshal(sc.Bytes(), &chunk); err != nil {
			return ChatResult{}, OllamaStats{}, fmt.Errorf("stream line: %w", err)
		}
		if chunk.Error != "" {
			return ChatResult{}, OllamaStats{}, errors.New(chunk.Error)
		}
		if frag := chunk.Message.Content; frag != "" {
			if sb.Len() == 0 {
				res.TTFT = time.Since(start)
			}
			sb.WriteString(frag)
			if onDelta != nil {
				onDelta(frag)
			}
		}
		if chunk.Done {
			return finish(start, res, sb.String(), chunk)
		}
	}
	return ChatResult{}, OllamaStats{}, streamErr(ctx, sc.Err())
}

func finish(start time.Time, res ChatResult, text string, chunk ollamaChunk) (ChatResult, OllamaStats, error) {
	res.Text = text
	res.Model = chunk.Model
	res.PromptTokens = chunk.PromptEvalCount
	res.CompletionTokens = chunk.EvalCount
	res.Total = time.Since(start)
	stats := OllamaStats{PromptEval: time.Duration(chunk.PromptEvalDuration), Eval: time.Duration(chunk.EvalDuration)}
	return res, stats, nil
}

// streamErr explains a stream that ended without its done line. A cancelled
// ctx is reported as such, so callers can tell it from a broken server.
func streamErr(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err == nil {
		err = io.ErrUnexpectedEOF
	}
	return fmt.Errorf("stream: %w", err)
}

// post sends req and returns the body of a successful streamed reply.
func (o *Ollama) post(ctx context.Context, req ChatRequest) (io.ReadCloser, error) {
	payload, err := json.Marshal(o.request(req))
	if err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, o.cfg.BaseURL+"/api/chat", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	resp, err := o.cfg.HTTP.Do(hreq)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer func() { _ = resp.Body.Close() }()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, bytes.TrimSpace(msg))
	}
	return resp.Body, nil
}

func (o *Ollama) request(req ChatRequest) ollamaRequest {
	msgs := make([]ollamaMessage, len(req.Messages))
	for i, m := range req.Messages {
		msgs[i] = ollamaMessage(m)
	}
	return ollamaRequest{
		Model:    o.cfg.Model,
		Messages: msgs,
		Format:   req.Schema,
		Stream:   true,
		Options: ollamaOptions{
			NumCtx: o.cfg.NumCtx, NumPredict: req.MaxTokens, Seed: req.Seed, Temperature: req.Temperature,
		},
	}
}
