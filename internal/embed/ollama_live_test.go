//go:build live

package embed

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"testing"
)

var record = flag.Bool("record", false, "rewrite "+recordings+" with the vectors the live model returns")

// TestOllamaEmbedLive embeds two lines with the Ollama at
// LOREKEEP_LLM_BASE_URL (default the local one), with qwen3-embedding:0.6b
// pulled. With -record it rewrites the replay file with that request and
// the model's vectors.
func TestOllamaEmbedLive(t *testing.T) {
	base := os.Getenv("LOREKEEP_LLM_BASE_URL")
	if base == "" {
		base = "http://127.0.0.1:11434"
	}
	texts := []string{"The Tongue is a causeway of laid stone.", "Odran cooks at the Galley."}
	e := NewOllama(base, liveModel)
	vecs, err := e.Embed(context.Background(), texts)
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if len(vecs) != len(texts) || e.Dim() == 0 {
		t.Fatalf("%d vectors of Dim %d, want %d of the model's dimension", len(vecs), e.Dim(), len(texts))
	}
	t.Logf("%s: %d dimensions", liveModel, e.Dim())
	if !*record {
		return
	}
	req, _ := json.Marshal(ollamaRequest{Model: liveModel, Input: texts})
	res, _ := json.Marshal(map[string]any{"model": liveModel, "embeddings": vecs})
	out, err := json.MarshalIndent([]exchange{{Request: req, Response: res}}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(recordings, append(out, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}
