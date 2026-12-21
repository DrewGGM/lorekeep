package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
)

// maxErrorBody bounds how much of a failed reply is quoted in the error.
const maxErrorBody = 512

// NewOllama returns an Embedder for the embed API of the Ollama server at
// baseURL. It does not contact the server: the dimension is read from the
// model's first reply, so Dim is 0 until one Embed has succeeded, and a
// later reply of another dimension is an error. The context passed to
// Embed is the only bound on how long a call takes.
func NewOllama(baseURL, model string) Embedder {
	return &ollama{baseURL: baseURL, model: model}
}

type ollama struct {
	baseURL, model string

	mu  sync.Mutex
	dim int
}

type ollamaRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type ollamaResponse struct {
	Embeddings [][]float32 `json:"embeddings"`
}

func (o *ollama) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	res, err := o.post(ctx, texts)
	if err != nil {
		return nil, fmt.Errorf("ollama embed %s: %w", o.model, err)
	}
	if err := o.check(texts, res.Embeddings); err != nil {
		return nil, fmt.Errorf("ollama embed %s: %w", o.model, err)
	}
	return res.Embeddings, nil
}

// check refuses a reply without one vector per text, or with vectors whose
// dimension differs from each other or from earlier replies; the first
// sound reply fixes the dimension.
func (o *ollama) check(texts []string, vecs [][]float32) error {
	if len(vecs) != len(texts) {
		return fmt.Errorf("%d vectors for %d texts", len(vecs), len(texts))
	}
	dim := len(vecs[0])
	if dim == 0 {
		return errors.New("empty vectors")
	}
	for i, v := range vecs {
		if len(v) != dim {
			return fmt.Errorf("vector %d has %d elements, the first has %d", i, len(v), dim)
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.dim != 0 && o.dim != dim {
		return fmt.Errorf("vectors of %d elements, earlier replies had %d", dim, o.dim)
	}
	o.dim = dim
	return nil
}

func (o *ollama) post(ctx context.Context, texts []string) (ollamaResponse, error) {
	payload, err := json.Marshal(ollamaRequest{Model: o.model, Input: texts})
	if err != nil {
		return ollamaResponse{}, fmt.Errorf("encode: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.baseURL+"/api/embed", bytes.NewReader(payload))
	if err != nil {
		return ollamaResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ollamaResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return ollamaResponse{}, fmt.Errorf("HTTP %d: %s", resp.StatusCode, bytes.TrimSpace(msg))
	}
	var res ollamaResponse
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return ollamaResponse{}, fmt.Errorf("decode: %w", err)
	}
	return res, nil
}

func (o *ollama) Dim() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.dim
}

func (o *ollama) Model() string { return o.model }
