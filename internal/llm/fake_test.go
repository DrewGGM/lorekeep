package llm_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"lorekeep/internal/llm"
	"lorekeep/internal/llm/llmtest"
)

func TestContract(t *testing.T) {
	llmtest.Run(t, func(*testing.T) llm.Client { return llm.NewFake(llm.DefaultFakeScript()) })
}

// decisionSchema mirrors the shape world.DecisionSchema produces: each
// action branch lists "type" first in required, then its arguments in order.
const decisionSchema = `{"type":"object","additionalProperties":false,"required":["actions","mood"],"properties":{
	"actions":{"type":"array","minItems":0,"maxItems":2,"items":{"anyOf":[
		{"type":"object","additionalProperties":false,"required":["type","place_id"],"properties":{
			"type":{"type":"string","enum":["move_to"]},"place_id":{"type":"string","enum":["causeway_head"]}}},
		{"type":"object","additionalProperties":false,"required":["type","item_id","to"],"properties":{
			"type":{"type":"string","enum":["give_item"]},"item_id":{"type":"string","enum":["rope"]},"to":{"type":"string","enum":["player"]}}},
		{"type":"object","additionalProperties":false,"required":["type","target_id","delta"],"properties":{
			"type":{"type":"string","enum":["adjust_trust"]},"target_id":{"type":"string","enum":["player"]},"delta":{"type":"integer","minimum":-10}}}
	]}},
	"mood":{"type":"string","enum":["neutral","warm"]}}}`

func decide(t *testing.T, playerLine string) string {
	t.Helper()
	c := llm.NewFake(llm.DefaultFakeScript())
	res, err := c.Chat(context.Background(), llm.ChatRequest{
		Messages: []llm.Message{{Role: "system", Content: "Decide."}, {Role: "user", Content: playerLine}},
		Schema:   json.RawMessage(decisionSchema),
	}, nil)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	return res.Text
}

func TestFakeDecisionFollowsProposeTags(t *testing.T) {
	tests := []struct {
		name string
		line string
		want string
	}{
		{name: "no tag proposes nothing", line: "Good evening.", want: `{"actions":[],"mood":"neutral"}`},
		{name: "tag without arguments", line: "Bye. [[propose:end_conversation]]",
			want: `{"actions":[{"type":"end_conversation"}],"mood":"neutral"}`},
		{name: "arguments fill the branch's fields in order", line: "Here. [[propose:give_item:rope:player]]",
			want: `{"actions":[{"item_id":"rope","to":"player","type":"give_item"}],"mood":"neutral"}`},
		{name: "integer field gets a number", line: "[[propose:adjust_trust:player:-5]]",
			want: `{"actions":[{"delta":-5,"target_id":"player","type":"adjust_trust"}],"mood":"neutral"}`},
		{name: "identifier outside the schema is proposed as written", line: "[[propose:move_to:nowhere]]",
			want: `{"actions":[{"place_id":"nowhere","type":"move_to"}],"mood":"neutral"}`},
		{name: "two tags give two actions in order", line: "[[propose:move_to:causeway_head]] [[propose:end_conversation]]",
			want: `{"actions":[{"place_id":"causeway_head","type":"move_to"},{"type":"end_conversation"}],"mood":"neutral"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := decide(t, tc.line); got != tc.want {
				t.Errorf("decision = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestFakeReadsTagsOnlyFromLastMessage(t *testing.T) {
	c := llm.NewFake(llm.DefaultFakeScript())
	res, err := c.Chat(context.Background(), llm.ChatRequest{
		Messages: []llm.Message{
			{Role: "user", Content: "Earlier line. [[propose:end_conversation]]"},
			{Role: "user", Content: "Current line."},
		},
		Schema: json.RawMessage(decisionSchema),
	}, nil)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if want := `{"actions":[],"mood":"neutral"}`; res.Text != want {
		t.Errorf("decision = %s, want %s", res.Text, want)
	}
}

func TestFakeTokensAreLengthOverFourRoundedUp(t *testing.T) {
	c := llm.NewFake(llm.FakeScript{Replies: []string{"Mind the cord."}})
	res, err := c.Chat(context.Background(), llm.ChatRequest{
		Messages: []llm.Message{{Role: "system", Content: "abcde"}, {Role: "user", Content: "fghij"}},
	}, nil)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	// Prompt: 10 bytes -> 3 tokens. Reply: 14 bytes -> 4 tokens.
	if res.Text != "Mind the cord." || res.PromptTokens != 3 || res.CompletionTokens != 4 {
		t.Errorf("result = %q, %d in, %d out; want \"Mind the cord.\", 3 in, 4 out",
			res.Text, res.PromptTokens, res.CompletionTokens)
	}
}

func TestFakeReplyDependsOnlyOnPrompt(t *testing.T) {
	req := llm.ChatRequest{Messages: []llm.Message{{Role: "user", Content: "Is the causeway open?"}}}
	var first string
	for i := range 3 {
		res, err := llm.NewFake(llm.DefaultFakeScript()).Chat(context.Background(), req, nil)
		if err != nil {
			t.Fatalf("Chat: %v", err)
		}
		if i == 0 {
			first = res.Text
		}
		if res.Text == "" || res.Text != first {
			t.Errorf("call %d replied %q, want the non-empty %q of the first call", i, res.Text, first)
		}
	}
}

func TestFakeDelayHoldsTheReply(t *testing.T) {
	const delay = 30 * time.Millisecond
	c := llm.NewFake(llm.DefaultFakeScript())
	res, err := c.Chat(context.Background(), llm.ChatRequest{
		Messages: []llm.Message{{Role: "user", Content: "Wait. [[delay:30]]"}},
	}, nil)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if res.TTFT < delay || res.Total < res.TTFT || res.Text == "" {
		t.Errorf("result = %+v, want a reply whose first fragment came after %v", res, delay)
	}
}
