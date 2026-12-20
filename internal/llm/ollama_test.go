package llm_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"lorekeep/internal/llm"
	"lorekeep/internal/llm/llmtest"
)

const (
	// recordings holds what TestOllamaLive saw; `go test -tags=live
	// -run TestOllamaLive -record` rewrites it.
	recordings = "testdata/ollama/contract.json"
	liveModel  = "qwen3:8b"
	liveNumCtx = 4096
)

// exchange is one recorded call: the request body and the stream lines the
// server sent back. Lines without a final done line mean the client left
// while the server was still generating.
type exchange struct {
	Request  json.RawMessage   `json:"request"`
	Response []json.RawMessage `json:"response"`
}

func ollamaConfig(baseURL string) llm.OllamaConfig {
	return llm.OllamaConfig{BaseURL: baseURL, Model: liveModel, NumCtx: liveNumCtx}
}

func TestContractOllama(t *testing.T) {
	srv := httptest.NewServer(replay(t, loadRecordings(t, recordings)))
	t.Cleanup(srv.Close)
	llmtest.Run(t, func(*testing.T) llm.Client { return llm.NewOllama(ollamaConfig(srv.URL)) })
}

func loadRecordings(t *testing.T, path string) []exchange {
	t.Helper()
	raw, err := fs.ReadFile(os.DirFS("."), path)
	if err != nil {
		t.Fatal(err)
	}
	var log []exchange
	if err := json.Unmarshal(raw, &log); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return log
}

// replay answers each request with the recording whose body matches it
// exactly, so a change in what the adapter sends fails here, not live.
func replay(t *testing.T, log []exchange) http.Handler {
	byBody := map[string]exchange{}
	for _, ex := range log {
		byBody[compact(t, ex.Request)] = ex
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		ex, ok := byBody[compact(t, body)]
		if !ok {
			t.Errorf("no recording for request %s", body)
			http.Error(w, "no recording", http.StatusInternalServerError)
			return
		}
		for _, line := range ex.Response {
			_, _ = w.Write(append(compactBytes(t, line), '\n'))
			w.(http.Flusher).Flush()
		}
		if !finished(t, ex) {
			<-r.Context().Done()
		}
	})
}

func finished(t *testing.T, ex exchange) bool {
	n := len(ex.Response)
	return n > 0 && strings.Contains(compact(t, ex.Response[n-1]), `"done":true`)
}

func compact(t *testing.T, raw []byte) string { return string(compactBytes(t, raw)) }

func compactBytes(t *testing.T, raw []byte) []byte {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		t.Errorf("compact %q: %v", raw, err)
	}
	return buf.Bytes()
}

func TestOllamaStatsComeFromTheLastLine(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"model":"qwen3:8b","message":{"role":"assistant","content":"Fog "},"done":false}`+"\n"+
			`{"model":"qwen3:8b","message":{"role":"assistant","content":"tonight."},"done":false}`+"\n"+
			`{"model":"qwen3:8b","message":{"role":"assistant","content":""},"done":true,"prompt_eval_count":21,`+
			`"prompt_eval_duration":4000000,"eval_count":3,"eval_duration":60000000}`+"\n")
	}))
	t.Cleanup(srv.Close)
	res, stats, err := llm.NewOllama(ollamaConfig(srv.URL)).ChatStats(context.Background(),
		llm.ChatRequest{Messages: []llm.Message{{Role: "user", Content: "Weather?"}}}, nil)
	if err != nil {
		t.Fatalf("ChatStats: %v", err)
	}
	if res.Text != "Fog tonight." || res.Model != liveModel || res.PromptTokens != 21 || res.CompletionTokens != 3 {
		t.Errorf("result = %+v, want \"Fog tonight.\" from qwen3:8b with 21 tokens in and 3 out", res)
	}
	if stats.PromptEval.Milliseconds() != 4 || stats.Eval.Milliseconds() != 60 {
		t.Errorf("stats = %+v, want 4 ms prompt evaluation and 60 ms generation", stats)
	}
}

func TestOllamaFailures(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{name: "error status quotes the server", status: http.StatusNotFound,
			body: `{"error":"model 'qwen3:8b' not found"}`, want: `HTTP 404: {"error":"model 'qwen3:8b' not found"}`},
		{name: "error line inside the stream", status: http.StatusOK,
			body: `{"error":"out of memory"}` + "\n", want: "out of memory"},
		{name: "stream that ends without its done line", status: http.StatusOK,
			body: `{"message":{"content":"Fog"},"done":false}` + "\n", want: "unexpected EOF"},
		{name: "line that is not JSON", status: http.StatusOK, body: "<html>\n", want: "stream line"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(srv.Close)
			_, err := llm.NewOllama(ollamaConfig(srv.URL)).Chat(context.Background(),
				llm.ChatRequest{Messages: []llm.Message{{Role: "user", Content: "Weather?"}}}, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one mentioning %q", err, tc.want)
			}
		})
	}
}
