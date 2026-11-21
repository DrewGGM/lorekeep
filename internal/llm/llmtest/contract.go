// Package llmtest is the contract every llm.Client adapter must pass, so the
// fake and the real providers stay interchangeable (ADR-0005).
package llmtest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"lorekeep/internal/llm"
)

const (
	roleSystem      = "system"
	roleUser        = "user"
	textMaxTokens   = 80
	schemaMaxTokens = 40
	longMaxTokens   = 2000
	maxConfidence   = 10
	cancelAfter     = 50 * time.Millisecond
	maxCancelDelay  = 200 * time.Millisecond
	// The fake waits on this tag; a real model is still generating the long
	// reply the prompt asks for when the context is cancelled.
	longPrompt = "Recite every number from one to three hundred in words. [[delay:5000]]"
)

// verdictSchema is small enough for any model to satisfy and exercises an
// enum, an integer range and a closed object.
var verdictSchema = json.RawMessage(`{"type":"object","additionalProperties":false,` +
	`"required":["answer","confidence"],"properties":{` +
	`"answer":{"type":"string","enum":["yes","no"]},` +
	`"confidence":{"type":"integer","minimum":1,"maximum":10}}}`)

// Run checks the behaviour mind relies on: streamed fragments, schema
// conformance, prompt cancellation and token accounting.
func Run(t *testing.T, newClient func(t *testing.T) llm.Client) {
	t.Run("streams text in several fragments", func(t *testing.T) {
		var fragments []string
		res := chat(t, newClient(t), textRequest(), func(s string) { fragments = append(fragments, s) })
		if len(fragments) < 2 || strings.Join(fragments, "") != res.Text {
			t.Errorf("fragments = %q, want two or more that join into the text %q", fragments, res.Text)
		}
	})
	t.Run("reply conforms to the schema", func(t *testing.T) {
		res := chat(t, newClient(t), schemaRequest(), nil)
		checkVerdict(t, res.Text)
	})
	t.Run("returns within 200 ms of cancellation", func(t *testing.T) {
		checkCancellation(t, newClient(t))
	})
	t.Run("counts prompt and completion tokens", func(t *testing.T) {
		for _, req := range []llm.ChatRequest{textRequest(), schemaRequest()} {
			res := chat(t, newClient(t), req, nil)
			if res.PromptTokens <= 0 || res.CompletionTokens <= 0 {
				t.Errorf("schema %t: tokens = %d in, %d out; want both above zero",
					req.Schema != nil, res.PromptTokens, res.CompletionTokens)
			}
		}
	})
}

func textRequest() llm.ChatRequest {
	return llm.ChatRequest{
		Messages: []llm.Message{
			{Role: roleSystem, Content: "You are a terse innkeeper in a coastal town."},
			{Role: roleUser, Content: "Describe tonight's weather in two short sentences."},
		},
		MaxTokens: textMaxTokens,
	}
}

func schemaRequest() llm.ChatRequest {
	return llm.ChatRequest{
		Messages: []llm.Message{
			{Role: roleSystem, Content: "Answer with the JSON object the schema describes."},
			{Role: roleUser, Content: "Is the sea salty?"},
		},
		Schema:    verdictSchema,
		MaxTokens: schemaMaxTokens,
	}
}

func chat(t *testing.T, c llm.Client, req llm.ChatRequest, onDelta func(string)) llm.ChatResult {
	t.Helper()
	res, err := c.Chat(context.Background(), req, onDelta)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	return res
}

func checkVerdict(t *testing.T, text string) {
	t.Helper()
	var v struct {
		Answer     *string `json:"answer"`
		Confidence *int    `json:"confidence"`
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(text)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("reply %q is not the schema's object: %v", text, err)
	}
	if v.Answer == nil || !slices.Contains([]string{"yes", "no"}, *v.Answer) {
		t.Errorf("reply %q: answer must be yes or no", text)
	}
	if v.Confidence == nil || *v.Confidence < 1 || *v.Confidence > maxConfidence {
		t.Errorf("reply %q: confidence must be an integer from 1 to 10", text)
	}
}

func checkCancellation(t *testing.T, c llm.Client) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := llm.ChatRequest{Messages: []llm.Message{{Role: roleUser, Content: longPrompt}}, MaxTokens: longMaxTokens}
	done := make(chan error, 1)
	go func() {
		_, err := c.Chat(ctx, req, nil)
		done <- err
	}()
	time.Sleep(cancelAfter)
	cancel()
	cancelled := time.Now()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Chat after cancel: err = %v, want context.Canceled", err)
		}
		if d := time.Since(cancelled); d > maxCancelDelay {
			t.Errorf("Chat returned %v after cancel, want at most %v", d, maxCancelDelay)
		}
	case <-time.After(maxCancelDelay):
		t.Errorf("Chat still running %v after cancel", maxCancelDelay)
	}
}
