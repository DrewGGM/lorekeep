package llm_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lorekeep/internal/llm"
	"lorekeep/internal/llm/llmtest"
)

// compatRecordings holds what TestOpenAICompatLive saw from Ollama's
// compatible endpoint: each reply is the data of its events in order, with
// "[DONE]" for the end of the stream. `go test -tags=live -run
// TestOpenAICompatLive -record` rewrites it.
const compatRecordings = "testdata/openaicompat/contract.json"

func compatConfig(baseURL string) llm.OpenAICompatConfig {
	return llm.OpenAICompatConfig{BaseURL: baseURL, Model: liveModel}
}

func TestContractOpenAICompat(t *testing.T) {
	srv := httptest.NewServer(replaySSE(t, loadRecordings(t, compatRecordings)))
	t.Cleanup(srv.Close)
	llmtest.Run(t, func(*testing.T) llm.Client { return llm.NewOpenAICompat(compatConfig(srv.URL + "/v1")) })
}

// replaySSE is replay for an event stream: it answers each request with the
// recording whose body matches it exactly.
func replaySSE(t *testing.T, log []exchange) http.Handler {
	byBody := map[string]exchange{}
	for _, ex := range log {
		byBody[compact(t, ex.Request)] = ex
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		ex, ok := byBody[compact(t, body)]
		if r.URL.Path != "/v1/chat/completions" || !ok {
			t.Errorf("no recording for %s %s", r.URL.Path, body)
			http.Error(w, "no recording", http.StatusInternalServerError)
			return
		}
		done := false
		for _, data := range ex.Response {
			var end string
			if json.Unmarshal(data, &end) == nil && end == "[DONE]" {
				done = true
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
				continue
			}
			_, _ = io.WriteString(w, "data: "+compact(t, data)+"\n\n")
			w.(http.Flusher).Flush()
		}
		if !done {
			<-r.Context().Done()
		}
	})
}

func compatRequest() llm.ChatRequest {
	return llm.ChatRequest{Messages: []llm.Message{{Role: "user", Content: "Weather?"}}}
}

// statusServer answers every call with status and body and counts the calls.
func statusServer(t *testing.T, status int, body string) (*httptest.Server, *atomic.Int64) {
	calls := new(atomic.Int64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, calls
}

func TestBreakerOpensAfterThree5xx(t *testing.T) {
	srv, calls := statusServer(t, http.StatusBadGateway, `{"error":{"message":"upstream"}}`)
	now := time.Unix(0, 0)
	cfg := compatConfig(srv.URL)
	cfg.Now = func() time.Time { return now }
	c := llm.NewOpenAICompat(cfg)
	chat := func() error {
		_, err := c.Chat(context.Background(), compatRequest(), nil)
		return err
	}
	for i := 1; i <= 2; i++ {
		if err := chat(); err == nil || errors.Is(err, llm.ErrUnavailable) {
			t.Fatalf("5xx number %d: err = %v, want a plain HTTP error", i, err)
		}
	}
	if err := chat(); !errors.Is(err, llm.ErrUnavailable) {
		t.Fatalf("third 5xx: err = %v, want ErrUnavailable", err)
	}
	now = now.Add(59 * time.Second)
	if err := chat(); !errors.Is(err, llm.ErrUnavailable) || calls.Load() != 3 {
		t.Fatalf("59 s later: err = %v after %d calls, want ErrUnavailable without a fourth call", err, calls.Load())
	}
	now = now.Add(time.Second)
	if err := chat(); !errors.Is(err, llm.ErrUnavailable) || calls.Load() != 4 {
		t.Fatalf("60 s later: err = %v after %d calls, want one call through that opens the circuit again", err, calls.Load())
	}
}

func TestBreakerCountsOnly5xxInARow(t *testing.T) {
	var status atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(int(status.Load()))
	}))
	t.Cleanup(srv.Close)
	c := llm.NewOpenAICompat(compatConfig(srv.URL))
	for _, s := range []int{503, 503, 400, 503, 503} {
		status.Store(int64(s))
		if _, err := c.Chat(context.Background(), compatRequest(), nil); errors.Is(err, llm.ErrUnavailable) {
			t.Fatalf("status %d: circuit open, but a 400 broke the run of 5xx", s)
		}
	}
}

func TestBreakerLeavesQuotaToErrQuota(t *testing.T) {
	srv, _ := statusServer(t, http.StatusTooManyRequests, `{"error":{"code":"insufficient_quota"}}`)
	_, err := llm.NewOpenAICompat(compatConfig(srv.URL)).Chat(context.Background(), compatRequest(), nil)
	if !errors.Is(err, llm.ErrQuota) || !strings.Contains(err.Error(), "insufficient_quota") {
		t.Errorf("err = %v, want ErrQuota quoting the provider", err)
	}
}

func TestOpenAICompatSendsTheKeyAsBearer(t *testing.T) {
	got := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `data: {"model":"m","choices":[{"delta":{"content":"Fog."}}]}`+"\n\n"+
			`data: {"model":"m","choices":[],"usage":{"prompt_tokens":5,"completion_tokens":2}}`+"\n\n"+
			": keep-alive\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	cfg := compatConfig(srv.URL)
	cfg.APIKey = "k-123"
	c := llm.NewOpenAICompat(cfg)
	if out := fmt.Sprintf("%+v %#v", c, cfg); strings.Contains(out, "k-123") {
		t.Errorf("printing the adapter shows the key: %s", out)
	}
	res, err := c.Chat(context.Background(), compatRequest(), nil)
	if auth := <-got; err != nil || auth != "Bearer k-123" {
		t.Fatalf("err = %v, Authorization = %q; want no error and Bearer k-123", err, auth)
	}
	if res.Text != "Fog." || res.Model != "m" || res.PromptTokens != 5 || res.CompletionTokens != 2 {
		t.Errorf("result = %+v, want Fog. from m with 5 tokens in and 2 out", res)
	}
}

// refusingServer refuses every request with a response format, as a model
// without schema support does, and answers the others with content. bodies
// returns the requests it got.
func refusingServer(t *testing.T, content string) (srv *httptest.Server, bodies func() []map[string]any) {
	var (
		mu   sync.Mutex
		seen []map[string]any
	)
	event, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": content}}}})
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		seen = append(seen, body)
		mu.Unlock()
		if _, ok := body["response_format"]; ok {
			http.Error(w, `{"error":{"message":"response_format json_schema is not supported"}}`, http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, "data: "+string(event)+"\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv, func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}
}

func schemaRequest(system string) llm.ChatRequest {
	return llm.ChatRequest{
		Messages: []llm.Message{{Role: "system", Content: system}, {Role: "user", Content: "Salty?"}},
		Schema:   json.RawMessage(`{"type":"object"}`),
	}
}

// A provider that refuses the response format gets the schema in the
// prompt from then on, and the adapter reports the fallback.
func TestOpenAICompatFallsBackToJSONInThePrompt(t *testing.T) {
	srv, bodies := refusingServer(t, "```json\n{\"answer\":\"yes\"}\n```")
	c := llm.NewOpenAICompat(compatConfig(srv.URL))
	for range 2 {
		res, err := c.Chat(context.Background(), schemaRequest("Be brief."), nil)
		if err != nil || res.Text != `{"answer":"yes"}` {
			t.Fatalf("Chat = %q, %v; want the JSON without its fence", res.Text, err)
		}
	}
	got := bodies()
	if !c.FreeJSON() || len(got) != 3 {
		t.Fatalf("FreeJSON = %t after %d calls, want true after 3 (one refused, two in the prompt)", c.FreeJSON(), len(got))
	}
	for i, body := range got[1:] {
		if _, ok := body["response_format"]; ok {
			t.Errorf("call %d after the refusal still sends response_format", i+2)
		}
	}
	system := got[2]["messages"].([]any)[0].(map[string]any)["content"].(string)
	if !strings.HasPrefix(system, "Be brief.\n\n") || !strings.HasSuffix(system, `{"type":"object"}`) {
		t.Errorf("system message = %q, want the original one followed by the schema", system)
	}
}

// A schema the provider finds invalid is an error of that call, not a
// sign that the model takes no schema.
func TestOpenAICompatKeepsTheSchemaOnAnInvalidSchema(t *testing.T) {
	srv, _ := statusServer(t, http.StatusBadRequest,
		`{"error":{"message":"Invalid schema for response_format 'reply': 'maxLength' is not supported"}}`)
	c := llm.NewOpenAICompat(compatConfig(srv.URL))
	if _, err := c.Chat(context.Background(), schemaRequest("Be brief."), nil); err == nil || c.FreeJSON() {
		t.Errorf("err = %v, FreeJSON = %t; want the 400 and the schema kept", err, c.FreeJSON())
	}
}

func TestOpenAICompatStripsOnlyALanguageTag(t *testing.T) {
	srv, _ := refusingServer(t, "```{\"a\":\n1}```")
	res, err := llm.NewOpenAICompat(compatConfig(srv.URL)).Chat(context.Background(), schemaRequest("Be brief."), nil)
	if err != nil || res.Text != "{\"a\":\n1}" {
		t.Errorf("Chat = %q, %v; want the JSON whole, its first line kept", res.Text, err)
	}
}

func TestOpenAICompatFailures(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "error event inside the stream", body: `data: {"error":{"message":"overloaded"}}` + "\n\n", want: "stream error: overloaded"},
		{name: "empty data line, then no DONE", body: "data: \n\n" + `data: {"choices":[]}` + "\n\n", want: "unexpected EOF"},
		{name: "stream that ends without DONE", body: `data: {"choices":[{"delta":{"content":"Fog"}}]}` + "\n\n", want: "unexpected EOF"},
		{name: "event that is not JSON", body: "data: <html>\n\n", want: "stream event"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := statusServer(t, http.StatusOK, tc.body)
			_, err := llm.NewOpenAICompat(compatConfig(srv.URL)).Chat(context.Background(), compatRequest(), nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one mentioning %q", err, tc.want)
			}
		})
	}
}
