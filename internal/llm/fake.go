package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	fakeModel     = "fake"
	bytesPerToken = 4
	keyActions    = "actions"
	keyType       = "type"
)

var (
	proposeTag = regexp.MustCompile(`\[\[propose:([^\]]+)\]\]`)
	delayTag   = regexp.MustCompile(`\[\[delay:(\d+)\]\]`)
)

// FakeScript is what the fake says when no tag tells it otherwise.
type FakeScript struct {
	// Replies are the speech lines; a hash of the prompt picks one, so the
	// same prompt always gets the same line. Each should have several words,
	// since the fake streams one word per fragment.
	Replies []string
}

// DefaultFakeScript is the script the smoke suite, the integration tests and
// `serve --provider fake` use.
func DefaultFakeScript() FakeScript {
	return FakeScript{Replies: []string{
		"The tide keeps its own hours, traveller.",
		"Mind the cord on the floor. It is drying.",
		"Ask the post, not me. I only tie the knots.",
	}}
}

type fake struct {
	script FakeScript
}

// NewFake returns a deterministic Client that answers from s and the prompt
// alone (AD-5). The last message, which carries the player's line, may hold
// tags: [[propose:<type>:<arg>...]] adds that action to a schema reply, and
// [[delay:<ms>]] waits that long before answering, or until ctx is done.
// NewFake panics if s has no replies.
func NewFake(s FakeScript) Client {
	if len(s.Replies) == 0 {
		panic("llm: fake script has no replies")
	}
	return fake{script: s}
}

func (f fake) Chat(ctx context.Context, req ChatRequest, onDelta func(string)) (ChatResult, error) {
	start := time.Now()
	if len(req.Messages) == 0 {
		return ChatResult{}, errors.New("fake chat: no messages")
	}
	last := req.Messages[len(req.Messages)-1].Content
	if err := wait(ctx, last); err != nil {
		return ChatResult{}, err
	}
	fragments, err := f.fragments(req, last)
	if err != nil {
		return ChatResult{}, err
	}
	res := ChatResult{Model: fakeModel, PromptTokens: tokens(promptText(req.Messages))}
	for i, frag := range fragments {
		if err := ctx.Err(); err != nil {
			return ChatResult{}, err
		}
		if i == 0 {
			res.TTFT = time.Since(start)
		}
		if onDelta != nil {
			onDelta(frag)
		}
	}
	res.Text = strings.Join(fragments, "")
	res.CompletionTokens = tokens(res.Text)
	res.Total = time.Since(start)
	return res, nil
}

// fragments is the reply to req in the pieces it is streamed in: a schema
// reply in one piece, speech one word at a time.
func (f fake) fragments(req ChatRequest, last string) ([]string, error) {
	if req.Schema != nil {
		text, err := decision(req.Schema, last)
		return []string{text}, err
	}
	return strings.SplitAfter(f.reply(req.Messages), " "), nil
}

func (f fake) reply(msgs []Message) string {
	h := fnv.New32a()
	// Writing to a hash never fails.
	_, _ = h.Write([]byte(promptText(msgs)))
	return f.script.Replies[int(h.Sum32())%len(f.script.Replies)]
}

func promptText(msgs []Message) string {
	var sb strings.Builder
	for _, m := range msgs {
		sb.WriteString(m.Content)
	}
	return sb.String()
}

// tokens is ceil(len(text)/4), a stable stand-in for a tokenizer.
func tokens(text string) int {
	return (len(text) + bytesPerToken - 1) / bytesPerToken
}

func wait(ctx context.Context, line string) error {
	m := delayTag.FindStringSubmatch(line)
	if m == nil {
		return ctx.Err()
	}
	ms, err := strconv.Atoi(m[1])
	if err != nil {
		return fmt.Errorf("fake chat: delay %s: %w", m[1], err)
	}
	timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// schema is the subset of JSON Schema the fake reads: enough for the
// decision schema world builds and for the contract suite's.
type schema struct {
	Type       string             `json:"type"`
	Enum       []any              `json:"enum"`
	Required   []string           `json:"required"`
	Properties map[string]*schema `json:"properties"`
	Items      *schema            `json:"items"`
	AnyOf      []*schema          `json:"anyOf"`
	MinItems   int                `json:"minItems"`
	Minimum    *float64           `json:"minimum"`
}

// decision builds the smallest document that satisfies raw, then appends to
// its actions array one action per propose tag in line. A proposal is
// written as given even when the schema would not allow it, so tests can
// make the model propose something the engine must reject.
func decision(raw json.RawMessage, line string) (string, error) {
	var s schema
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", fmt.Errorf("fake chat: schema: %w", err)
	}
	doc := s.minimal()
	if obj, ok := doc.(map[string]any); ok && s.Properties[keyActions] != nil {
		for _, m := range proposeTag.FindAllStringSubmatch(line, -1) {
			actions, _ := obj[keyActions].([]any)
			obj[keyActions] = append(actions, s.Properties[keyActions].proposal(strings.Split(m[1], ":")))
		}
	}
	// The document holds only maps, slices, strings and numbers.
	text, _ := json.Marshal(doc)
	return string(text), nil
}

func (s *schema) minimal() any {
	switch {
	case len(s.Enum) > 0:
		return s.Enum[0]
	case len(s.AnyOf) > 0:
		return s.AnyOf[0].minimal()
	}
	switch s.Type {
	case "object":
		obj := map[string]any{}
		for _, name := range s.Required {
			obj[name] = s.Properties[name].minimal()
		}
		return obj
	case "array":
		items := []any{}
		for range s.MinItems {
			items = append(items, s.Items.minimal())
		}
		return items
	case "integer", "number":
		if s.Minimum != nil {
			return *s.Minimum
		}
		return 0
	case "boolean":
		return false
	}
	return ""
}

// proposal turns tag [type, arg...] into an action, naming the arguments
// after the required fields of the branch for that type, in order. A type
// with no branch keeps only its type.
func (s *schema) proposal(tag []string) map[string]any {
	action := map[string]any{keyType: tag[0]}
	if s.Items == nil {
		return action
	}
	i := slices.IndexFunc(s.Items.AnyOf, func(b *schema) bool {
		t := b.Properties[keyType]
		return t != nil && slices.Contains(t.Enum, any(tag[0]))
	})
	if i < 0 {
		return action
	}
	branch := s.Items.AnyOf[i]
	names := slices.DeleteFunc(slices.Clone(branch.Required), func(n string) bool { return n == keyType })
	for j, arg := range tag[1:min(len(tag), len(names)+1)] {
		action[names[j]] = argValue(branch.Properties[names[j]], arg)
	}
	return action
}

func argValue(field *schema, arg string) any {
	if field != nil && len(field.AnyOf) > 0 {
		field = field.AnyOf[0]
	}
	if field != nil && field.Type == "integer" {
		if n, err := strconv.Atoi(arg); err == nil {
			return n
		}
	}
	return arg
}
