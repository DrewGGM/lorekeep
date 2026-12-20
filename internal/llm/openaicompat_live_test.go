//go:build live

package llm_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"lorekeep/internal/llm"
	"lorekeep/internal/llm/llmtest"
)

// TestOpenAICompatLive runs the contract against the compatible endpoint
// of the Ollama at LOREKEEP_LLM_BASE_URL (default the local one), with or
// without its /v1, with qwen3:8b pulled, the model TestOllamaLive records.
func TestOpenAICompatLive(t *testing.T) {
	base := os.Getenv("LOREKEEP_LLM_BASE_URL")
	if base == "" {
		base = "http://127.0.0.1:11434"
	}
	rec := newRecorder(compatRecordings, sseData)
	llmtest.Run(t, func(*testing.T) llm.Client {
		cfg := compatConfig(strings.TrimSuffix(base, "/v1") + "/v1")
		cfg.HTTP = &http.Client{Transport: rec}
		return llm.NewOpenAICompat(cfg)
	})
	if *record && !t.Failed() {
		rec.write(t)
	}
}

// sseData keeps the data of an event line; the end of the stream is kept
// as the JSON string "[DONE]".
func sseData(line []byte) (json.RawMessage, bool) {
	data, ok := bytes.CutPrefix(line, []byte("data: "))
	if !ok {
		return nil, false
	}
	if string(data) == "[DONE]" {
		return json.RawMessage(`"[DONE]"`), true
	}
	return data, true
}
