//go:build live

package llm_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"os"
	"sync"
	"testing"

	"lorekeep/internal/llm"
	"lorekeep/internal/llm/llmtest"
)

var record = flag.Bool("record", false, "rewrite the replay files under testdata from what the live server sends")

// TestOllamaLive runs the contract against the Ollama at
// LOREKEEP_LLM_BASE_URL (default the local one) with qwen3:8b pulled.
func TestOllamaLive(t *testing.T) {
	base := os.Getenv("LOREKEEP_LLM_BASE_URL")
	if base == "" {
		base = "http://127.0.0.1:11434"
	}
	rec := newRecorder(recordings, nil)
	llmtest.Run(t, func(*testing.T) llm.Client {
		cfg := ollamaConfig(base)
		cfg.HTTP = &http.Client{Transport: rec}
		return llm.NewOllama(cfg)
	})
	t.Run("reports prompt evaluation and generation time", func(t *testing.T) {
		res, stats, err := llm.NewOllama(ollamaConfig(base)).ChatStats(context.Background(), llm.ChatRequest{
			Messages:  []llm.Message{{Role: "user", Content: "Name one colour of the sea."}},
			MaxTokens: 20,
		}, nil)
		if err != nil {
			t.Fatalf("ChatStats: %v", err)
		}
		if res.Model != liveModel || stats.PromptEval <= 0 || stats.Eval <= 0 {
			t.Errorf("model %q, stats %+v; want %s with both durations above zero", res.Model, stats, liveModel)
		}
	})
	if *record && !t.Failed() {
		rec.write(t)
	}
}

// recorder is a transport that keeps the first exchange for each distinct
// request body, so the replays in the contract tests serve what the real
// server sent. keep turns a line of the reply into what is logged, or
// reports that it is not logged.
type recorder struct {
	path string
	keep func(line []byte) (json.RawMessage, bool)
	mu   sync.Mutex
	seen map[string]bool
	log  []exchange
}

// newRecorder returns a recorder that writes to path; a nil keep logs every
// line as it came.
func newRecorder(path string, keep func([]byte) (json.RawMessage, bool)) *recorder {
	if keep == nil {
		keep = func(line []byte) (json.RawMessage, bool) { return line, true }
	}
	return &recorder{path: path, keep: keep, seen: map[string]bool{}}
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	i := r.add(body)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil || i < 0 {
		return resp, err
	}
	resp.Body = &tee{ReadCloser: resp.Body, done: func(sent []byte) { r.setResponse(i, sent) }}
	return resp, nil
}

// add logs body and returns its index, or -1 if an earlier call sent it.
func (r *recorder) add(body []byte) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.seen[string(body)] {
		return -1
	}
	r.seen[string(body)] = true
	r.log = append(r.log, exchange{Request: body, Response: []json.RawMessage{}})
	return len(r.log) - 1
}

// setResponse keeps the complete lines of sent; a line cut by cancellation
// is dropped.
func (r *recorder) setResponse(i int, sent []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	lines := bytes.Split(sent, []byte("\n"))
	for _, line := range lines[:len(lines)-1] {
		if kept, ok := r.keep(line); ok {
			r.log[i].Response = append(r.log[i].Response, kept)
		}
	}
}

func (r *recorder) write(t *testing.T) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out, err := json.MarshalIndent(r.log, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.path, append(out, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

// tee hands everything read through it to done when it is closed.
type tee struct {
	io.ReadCloser
	buf  bytes.Buffer
	done func([]byte)
}

func (t *tee) Read(p []byte) (int, error) {
	n, err := t.ReadCloser.Read(p)
	t.buf.Write(p[:n])
	return n, err
}

func (t *tee) Close() error {
	t.done(t.buf.Bytes())
	return t.ReadCloser.Close()
}
