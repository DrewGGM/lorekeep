// Package llm is the port to chat models. Adapters translate ChatRequest to
// their provider's dialect, so no provider type crosses this package's API
// (ADR-0005).
package llm

import (
	"context"
	"encoding/json"
	"time"
)

// Message is one chat message. Role is system, user or assistant.
type Message struct {
	Role    string
	Content string
}

// Priority orders requests when one model serves several callers.
type Priority int

const (
	// Interactive requests serve a turn the player is waiting on.
	Interactive Priority = iota
	// Background requests run only when nothing interactive is pending.
	Background
)

// ChatRequest is one call to the model. When Schema is set the reply must
// be a JSON document that satisfies it.
type ChatRequest struct {
	Messages    []Message
	Schema      json.RawMessage
	MaxTokens   int
	Temperature float64
	Seed        int64
	Priority    Priority
}

// ChatResult is a finished call: the whole text, the token counts the
// provider charged and the time to the first fragment and to the end.
type ChatResult struct {
	Text             string
	PromptTokens     int
	CompletionTokens int
	TTFT             time.Duration
	Total            time.Duration
	Model            string
}

// Client talks to one chat model. Chat calls onDelta, which may be nil, with
// each text fragment as it arrives and returns when the reply is complete or
// ctx is done.
type Client interface {
	Chat(ctx context.Context, req ChatRequest, onDelta func(string)) (ChatResult, error)
}
