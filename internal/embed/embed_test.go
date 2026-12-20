package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

const (
	// recordings holds requests to the Ollama embed API and their replies.
	// The committed file was written by hand from the reply format in the
	// Ollama documentation, since no model was available to record one;
	// `go test -tags=live -run TestOllamaEmbedLive -record` replaces it with
	// a live reply (Q-3).
	recordings = "testdata/ollama.json"
	liveModel  = "qwen3-embedding:0.6b"
)

func TestCodecRoundTrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		bits := rapid.SliceOf(rapid.Uint32()).Draw(t, "bits")
		v := make([]float32, len(bits))
		for i, b := range bits {
			v[i] = math.Float32frombits(b)
		}
		got, err := Decode(Encode(v))
		if err != nil {
			t.Fatalf("Decode: %v", err)
		}
		if len(got) != len(v) {
			t.Fatalf("decoded %d floats, want %d", len(got), len(v))
		}
		// Bits, not values, so NaNs and negative zero count too.
		for i := range v {
			if math.Float32bits(got[i]) != bits[i] {
				t.Fatalf("float %d = %#x, want %#x", i, math.Float32bits(got[i]), bits[i])
			}
		}
	})
}

func TestDecodeRejectsAPartialFloat(t *testing.T) {
	if _, err := Decode([]byte{1, 2, 3, 4, 5}); err == nil {
		t.Error("Decode(5 bytes) = nil error, want one")
	}
}

// TopK must pick what scoring every vector and sorting them all would,
// however many goroutines the vectors are split across.
func TestTopKMatchesAFullSort(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		dim := rapid.IntRange(1, 9).Draw(t, "dim")
		// A few values only, so equal scores, and their order, come up.
		elem := rapid.SampledFrom([]float32{-1, -0.5, 0, 0.5, 1, 2})
		vecs := rapid.SliceOfN(rapid.SliceOfN(elem, dim, dim), 0, 30).Draw(t, "vecs")
		q := rapid.SliceOfN(elem, dim, dim).Draw(t, "q")
		k := rapid.IntRange(-1, len(vecs)+2).Draw(t, "k")
		parts := rapid.IntRange(1, 8).Draw(t, "parts")

		all := fullSort(q, vecs)
		want := all[:max(0, min(k, len(all)))]
		if got := topK(q, vecs, k, parts); len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) {
			t.Fatalf("topK(k=%d, parts=%d) = %v, want %v", k, parts, got, want)
		}
	})
}

// fullSort scores every vector and sorts them all, best first, ties in the
// order of vecs.
func fullSort(q []float32, vecs [][]float32) []Hit {
	all := make([]Hit, len(vecs))
	for i, v := range vecs {
		all[i] = Hit{Index: i, Score: cosine(q, v, norm(q))}
	}
	slices.SortStableFunc(all, func(a, b Hit) int {
		if a.Score > b.Score {
			return -1
		}
		if a.Score < b.Score {
			return 1
		}
		return 0
	})
	return all
}

func TestTopKSplitsALargeSet(t *testing.T) {
	vecs := make([][]float32, 3*minPart)
	for i := range vecs {
		vecs[i] = []float32{float32(i%5) - 2, float32(i%7) - 3}
	}
	q := []float32{1, 0.5}
	if got, want := TopK(q, vecs, 20), fullSort(q, vecs)[:20]; !reflect.DeepEqual(got, want) {
		t.Errorf("TopK = %v\nwant %v", got, want)
	}
}

func TestTopKRefusesAVectorOfAnotherLength(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("TopK with a short vector did not panic")
		}
	}()
	TopK([]float32{1, 0}, [][]float32{{1, 0}, {1}}, 1)
}

func TestTopKRanksANaNScoreLast(t *testing.T) {
	nan := float32(math.NaN())
	got := TopK([]float32{1, 0}, [][]float32{{nan, 0}, {-1, 0}, {1, 0}}, 3)
	if len(got) != 3 || got[0].Index != 2 || got[1].Index != 1 || got[2].Index != 0 {
		t.Errorf("TopK = %v, want indexes 2, 1, then the NaN vector 0", got)
	}
}

func TestTopKScoresCosine(t *testing.T) {
	vecs := [][]float32{{0, 0}, {3, 4}, {-1, 0}, {0, 2}}
	got := TopK([]float32{1, 0}, vecs, 4)
	want := []Hit{{Index: 1, Score: 0.6}, {Index: 0, Score: 0}, {Index: 3, Score: 0}, {Index: 2, Score: -1}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("TopK = %v, want %v (a zero vector scores 0)", got, want)
	}
}

func TestFakeIsDeterministicAndUnitLength(t *testing.T) {
	e := NewFake(13)
	texts := []string{"the bell", "the bell", "the tide", ""}
	first, err := e.Embed(context.Background(), texts)
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	again, _ := NewFake(13).Embed(context.Background(), texts)
	if !reflect.DeepEqual(first, again) || !reflect.DeepEqual(first[0], first[1]) {
		t.Error("the fake gave different vectors for the same text")
	}
	if reflect.DeepEqual(first[0], first[2]) {
		t.Error("the fake gave the same vector for different texts")
	}
	for i, v := range first {
		if len(v) != 13 || math.Abs(float64(norm(v))-1) > 1e-5 {
			t.Errorf("vector %d: %d elements, norm %v; want 13 and 1", i, len(v), norm(v))
		}
	}
	if e.Dim() != 13 || e.Model() != "fake" {
		t.Errorf("Dim, Model = %d, %q; want 13, fake", e.Dim(), e.Model())
	}
}

// exchange is one recorded call to /api/embed.
type exchange struct {
	Request  json.RawMessage `json:"request"`
	Response json.RawMessage `json:"response"`
}

func loadRecordings(t *testing.T) []exchange {
	t.Helper()
	raw, err := os.ReadFile(recordings)
	if err != nil {
		t.Fatal(err)
	}
	var log []exchange
	if err := json.Unmarshal(raw, &log); err != nil {
		t.Fatalf("%s: %v", recordings, err)
	}
	return log
}

// TestOllamaReplaysRecordings checks what the adapter sends against the
// recorded request, compacted, so a change in the request fails here and
// not against a live server, and that the dimension comes from the reply.
func TestOllamaReplaysRecordings(t *testing.T) {
	for _, ex := range loadRecordings(t) {
		var req ollamaRequest
		var res ollamaResponse
		if err := json.Unmarshal(ex.Request, &req); err != nil {
			t.Fatalf("recorded request %s: %v", ex.Request, err)
		}
		if err := json.Unmarshal(ex.Response, &res); err != nil {
			t.Fatalf("recorded reply %s: %v", ex.Response, err)
		}
		srv := replay(t, ex)
		e := NewOllama(srv.URL, req.Model)
		if e.Dim() != 0 {
			t.Errorf("Dim before any call = %d, want 0", e.Dim())
		}
		got, err := e.Embed(context.Background(), req.Input)
		srv.Close()
		if err != nil {
			t.Fatalf("Embed: %v", err)
		}
		if !reflect.DeepEqual(got, res.Embeddings) || e.Dim() != len(res.Embeddings[0]) || e.Model() != req.Model {
			t.Errorf("Embed = %v, Dim %d, Model %q; want the recorded vectors, %d and %q",
				got, e.Dim(), e.Model(), len(res.Embeddings[0]), req.Model)
		}
	}
}

// replay answers one recorded exchange and fails t if the request is not
// the recorded one.
func replay(t *testing.T, ex exchange) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/api/embed" || compact(t, body) != compact(t, ex.Request) {
			t.Errorf("request %s %s, want /api/embed %s", r.URL.Path, body, ex.Request)
		}
		_, _ = w.Write(ex.Response)
	}))
}

func compact(t *testing.T, raw []byte) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		t.Errorf("compact %q: %v", raw, err)
	}
	return buf.String()
}

func TestOllamaFailures(t *testing.T) {
	tests := []struct {
		name, body string
		status     int
		want       string
	}{
		{name: "error status quotes the server", status: http.StatusNotFound,
			body: `{"error":"model not found"}`, want: `HTTP 404: {"error":"model not found"}`},
		{name: "reply that is not JSON", status: http.StatusOK, body: "<html>", want: "decode"},
		{name: "fewer vectors than texts", status: http.StatusOK,
			body: `{"embeddings":[[1,0]]}`, want: "1 vectors for 2 texts"},
		{name: "vectors of different lengths", status: http.StatusOK,
			body: `{"embeddings":[[1,0],[1,0,0]]}`, want: "vector 1 has 3 elements, the first has 2"},
		{name: "empty vectors", status: http.StatusOK,
			body: `{"embeddings":[[],[]]}`, want: "empty vectors"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(srv.Close)
			_, err := NewOllama(srv.URL, liveModel).Embed(context.Background(), []string{"a", "b"})
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), liveModel) {
				t.Errorf("err = %v, want one naming %s and containing %q", err, liveModel, tc.want)
			}
		})
	}
}

func TestOllamaRefusesAChangeOfDimension(t *testing.T) {
	replies := []string{`{"embeddings":[[1,0,0]]}`, `{"embeddings":[[1,0]]}`}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, replies[0])
		replies = replies[1:]
	}))
	t.Cleanup(srv.Close)
	e := NewOllama(srv.URL, liveModel)
	if _, err := e.Embed(context.Background(), []string{"a"}); err != nil || e.Dim() != 3 {
		t.Fatalf("first Embed: %v, Dim %d; want nil and 3", err, e.Dim())
	}
	if _, err := e.Embed(context.Background(), []string{"b"}); err == nil || e.Dim() != 3 {
		t.Errorf("second Embed: %v, Dim %d; want an error and 3 kept", err, e.Dim())
	}
}

func TestOllamaEmbedsNothingWithoutACall(t *testing.T) {
	got, err := NewOllama("http://127.0.0.1:1", liveModel).Embed(context.Background(), nil)
	if got != nil || err != nil {
		t.Errorf("Embed(nil) = %v, %v; want nil, nil", got, err)
	}
}
