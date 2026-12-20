//go:build integration

package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"

	"lorekeep/internal/api"
	"lorekeep/internal/session"
	"lorekeep/internal/world"
)

type harness struct {
	t       *testing.T
	srv     *httptest.Server
	store   *session.Store
	dataDir string
	router  routers.Router
}

type reply struct {
	status int
	header http.Header
	body   []byte
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	def, err := world.Load(os.DirFS("../../worlddata"))
	if err != nil {
		t.Fatalf("world.Load: %v", err)
	}
	dataDir := t.TempDir()
	store, err := session.OpenStore(dataDir)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	srv := httptest.NewServer(api.New(api.Deps{Store: store, World: def, Mode: "local", Provider: "fake"}))
	t.Cleanup(func() {
		srv.Close()
		_ = store.Close()
	})
	return &harness{t: t, srv: srv, store: store, dataDir: dataDir, router: contractRouter(t)}
}

// on returns h reporting to t, for use inside a subtest: failing the parent
// test from a subtest is not allowed.
func (h *harness) on(t *testing.T) *harness {
	c := *h
	c.t = t
	return &c
}

func contractRouter(t *testing.T) routers.Router {
	t.Helper()
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatalf("load contract: %v", err)
	}
	// The contract names the default address; httptest listens on a random port.
	doc.Servers = nil
	router, err := legacy.NewRouter(doc)
	if err != nil {
		t.Fatalf("contract router: %v", err)
	}
	return router
}

// send performs a request without checking the reply against the contract.
func (h *harness) send(method, path, token, body string, header http.Header) reply {
	h.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, h.srv.URL+path, strings.NewReader(body))
	if err != nil {
		h.t.Fatalf("new request: %v", err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := h.srv.Client().Do(req)
	if err != nil {
		h.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		h.t.Fatalf("read body: %v", err)
	}
	return reply{status: resp.StatusCode, header: resp.Header, body: data}
}

// do performs a request and checks the reply against the contract.
func (h *harness) do(method, path, token, body string) reply {
	h.t.Helper()
	rep := h.send(method, path, token, body, nil)
	h.check(method, path, rep)
	return rep
}

// check fails the test unless rep is a reply the contract documents for
// that operation, status included.
func (h *harness) check(method, path string, rep reply) {
	h.t.Helper()
	req := httptest.NewRequest(method, path, nil)
	route, params, err := h.router.FindRoute(req)
	if err != nil {
		h.t.Fatalf("%s %s is not in the contract: %v", method, path, err)
	}
	input := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{Request: req, PathParams: params, Route: route},
		Status:                 rep.status,
		Header:                 rep.header,
		Options:                &openapi3filter.Options{IncludeResponseStatus: true},
	}
	input.SetBodyBytes(rep.body)
	if err := openapi3filter.ValidateResponse(context.Background(), input); err != nil {
		h.t.Errorf("%s %s -> %d %s violates the contract: %v", method, path, rep.status, rep.body, err)
	}
}

type created struct {
	SessionID string     `json:"session_id"`
	Token     string     `json:"token"`
	State     world.View `json:"state"`
}

func (h *harness) create() created {
	h.t.Helper()
	rep := h.do(http.MethodPost, "/v1/sessions", "", "{}")
	if rep.status != http.StatusCreated {
		h.t.Fatalf("create: %d %s", rep.status, rep.body)
	}
	var c created
	if err := json.Unmarshal(rep.body, &c); err != nil {
		h.t.Fatalf("decode create: %v", err)
	}
	return c
}

func errorCode(t *testing.T, rep reply) string {
	t.Helper()
	var env struct{ Error struct{ Code string } }
	if err := json.Unmarshal(rep.body, &env); err != nil {
		t.Fatalf("decode error envelope %s: %v", rep.body, err)
	}
	return env.Error.Code
}

func TestCreateSessionReturnsStartState(t *testing.T) {
	h := newHarness(t)
	want := world.View{
		Minute: 720, Place: world.Ref{ID: "causeway_head", Name: "Tonguehead"},
		Characters: []world.Ref{{ID: "nell", Name: "Nell Avesk"}}, Carried: []world.Ref{}, VisibleItems: []world.Ref{{ID: "lantern", Name: "lantern"}},
	}
	bodies := []struct{ name, body string }{{"no body", ""}, {"empty object", "{}"}}
	for _, tc := range bodies {
		t.Run(tc.name, func(t *testing.T) {
			rep := h.on(t).do(http.MethodPost, "/v1/sessions", "", tc.body)
			if rep.status != http.StatusCreated {
				t.Fatalf("status %d %s", rep.status, rep.body)
			}
			var c created
			if err := json.Unmarshal(rep.body, &c); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if c.SessionID == "" || c.Token == "" || !reflect.DeepEqual(c.State, want) {
				t.Errorf("created = %+v, want an id, a token and state %+v", c, want)
			}
		})
	}
}

func TestGetStateReturnsPersistedState(t *testing.T) {
	h := newHarness(t)
	c := h.create()
	rep := h.do(http.MethodGet, "/v1/sessions/"+c.SessionID+"/state", c.Token, "")
	if rep.status != http.StatusOK {
		t.Fatalf("status %d %s", rep.status, rep.body)
	}
	var got world.View
	if err := json.Unmarshal(rep.body, &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !reflect.DeepEqual(got, c.State) {
		t.Errorf("state = %+v, want the state returned at creation %+v", got, c.State)
	}
}

func TestDeleteSessionRemovesIt(t *testing.T) {
	h := newHarness(t)
	c := h.create()
	if rep := h.do(http.MethodDelete, "/v1/sessions/"+c.SessionID, c.Token, ""); rep.status != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rep.status, rep.body)
	}
	rep := h.do(http.MethodGet, "/v1/sessions/"+c.SessionID+"/state", c.Token, "")
	if rep.status != http.StatusNotFound || errorCode(t, rep) != "SESSION_NOT_FOUND" {
		t.Errorf("state after delete = %d %s, want 404 SESSION_NOT_FOUND", rep.status, rep.body)
	}
}

func TestHealthReportsProvider(t *testing.T) {
	h := newHarness(t)
	rep := h.do(http.MethodGet, "/v1/health", "", "")
	want := `{"provider":{"circuit":"closed","name":"fake"},"status":"ok"}` + "\n"
	if rep.status != http.StatusOK || string(rep.body) != want {
		t.Errorf("health = %d %s, want 200 %s", rep.status, rep.body, want)
	}
}

func TestSessionRoutesRequireBearerToken(t *testing.T) {
	h := newHarness(t)
	c := h.create()
	routes := []struct{ method, path string }{
		{http.MethodGet, "/v1/sessions/" + c.SessionID + "/state"},
		{http.MethodDelete, "/v1/sessions/" + c.SessionID},
	}
	headers := []struct{ name, value string }{
		{"no header", ""},
		{"basic scheme", "Basic " + c.Token},
		{"bearer without token", "Bearer "},
		{"token without scheme", c.Token},
	}
	for _, rt := range routes {
		for _, hd := range headers {
			t.Run(rt.method+" "+hd.name, func(t *testing.T) {
				header := http.Header{}
				if hd.value != "" {
					header.Set("Authorization", hd.value)
				}
				rep := h.on(t).send(rt.method, rt.path, "", "", header)
				h.on(t).check(rt.method, rt.path, rep)
				if rep.status != http.StatusUnauthorized || errorCode(t, rep) != "UNAUTHORIZED" {
					t.Errorf("got %d %s, want 401 UNAUTHORIZED", rep.status, rep.body)
				}
			})
		}
	}
	// The session survived every unauthenticated DELETE.
	if rep := h.do(http.MethodGet, "/v1/sessions/"+c.SessionID+"/state", c.Token, ""); rep.status != http.StatusOK {
		t.Errorf("state with the right token = %d %s, want 200", rep.status, rep.body)
	}
}

// AB-5: a wrong token must not tell an attacker that the session exists.
func TestWrongTokenAndMissingSessionGiveIdenticalNotFound(t *testing.T) {
	h := newHarness(t)
	c := h.create()
	missing := strings.Repeat("0", len(c.SessionID))
	routes := []struct{ method, suffix string }{
		{http.MethodGet, "/state"},
		{http.MethodDelete, ""},
	}
	for _, rt := range routes {
		t.Run(rt.method, func(t *testing.T) {
			wrongToken := h.on(t).do(rt.method, "/v1/sessions/"+c.SessionID+rt.suffix, "wrong-"+c.Token, "")
			noSession := h.on(t).do(rt.method, "/v1/sessions/"+missing+rt.suffix, c.Token, "")
			if wrongToken.status != http.StatusNotFound || errorCode(t, wrongToken) != "SESSION_NOT_FOUND" {
				t.Errorf("wrong token = %d %s, want 404 SESSION_NOT_FOUND", wrongToken.status, wrongToken.body)
			}
			if wrongToken.status != noSession.status || !bytes.Equal(wrongToken.body, noSession.body) ||
				!reflect.DeepEqual(wrongToken.header.Values("Content-Type"), noSession.header.Values("Content-Type")) ||
				wrongToken.header.Get("Content-Length") != noSession.header.Get("Content-Length") {
				t.Errorf("wrong token %d %q differs from missing session %d %q",
					wrongToken.status, wrongToken.body, noSession.status, noSession.body)
			}
		})
	}
}

func TestInvalidCreateBodyIsRejected(t *testing.T) {
	h := newHarness(t)
	tests := []struct {
		name    string
		body    string
		details string
	}{
		{name: "unknown field", body: `{"mode":"eval"}`, details: `{"field":"mode"}`},
		{name: "array instead of object", body: `[]`},
		{name: "string instead of object", body: `"session"`},
		{name: "malformed JSON", body: `{`},
		{name: "trailing value", body: `{} {}`},
		{name: "larger than 8 KB", body: "{}" + strings.Repeat(" ", 8<<10), details: `{"max_bytes":8192}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rep := h.on(t).do(http.MethodPost, "/v1/sessions", "", tc.body)
			if rep.status != http.StatusBadRequest || errorCode(t, rep) != "INVALID_REQUEST" {
				t.Fatalf("got %d %s, want 400 INVALID_REQUEST", rep.status, rep.body)
			}
			var env struct {
				Error struct{ Details json.RawMessage }
			}
			_ = json.Unmarshal(rep.body, &env)
			if got := string(env.Error.Details); got != tc.details {
				t.Errorf("details = %s, want %q", got, tc.details)
			}
		})
	}
}

func TestInternalErrorHidesDetails(t *testing.T) {
	h := newHarness(t)
	_ = h.store.Close()
	rep := h.do(http.MethodPost, "/v1/sessions", "", "")
	want := `{"error":{"code":"INTERNAL_ERROR","message":"Something went wrong."}}` + "\n"
	if rep.status != http.StatusInternalServerError || string(rep.body) != want {
		t.Errorf("got %d %s, want 500 %s", rep.status, rep.body, want)
	}
}

func TestNoCORSHeadersForForeignOrigin(t *testing.T) {
	h := newHarness(t)
	origin := http.Header{"Origin": {"https://elsewhere.example"}}
	preflight := http.Header{
		"Origin":                         {"https://elsewhere.example"},
		"Access-Control-Request-Method":  {"POST"},
		"Access-Control-Request-Headers": {"authorization, content-type"},
	}
	tests := []struct {
		name   string
		method string
		path   string
		header http.Header
	}{
		{name: "simple request", method: http.MethodGet, path: "/v1/health", header: origin},
		{name: "create from a foreign page", method: http.MethodPost, path: "/v1/sessions", header: origin},
		{name: "preflight", method: http.MethodOptions, path: "/v1/sessions", header: preflight},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rep := h.on(t).send(tc.method, tc.path, "", "", tc.header)
			for name := range rep.header {
				if strings.HasPrefix(strings.ToLower(name), "access-control-") {
					t.Errorf("header %s: %v present, want no CORS headers", name, rep.header[name])
				}
			}
		})
	}
}

// encoding/json matches keys regardless of case; the contract allows only
// the exact names, so the server must refuse the rest.
func TestBodyKeysMustMatchExactly(t *testing.T) {
	h := newHarness(t)
	c := h.create()
	ids := `"turn_id":"7d4c2b9e-1f3a-4e6b-8c5d-2a9f0e1b3c4d","character_id":"nell"`
	tests := []struct{ name, body, field string }{
		{name: "key in capitals", body: `{"TURN_ID":"7d4c2b9e-1f3a-4e6b-8c5d-2a9f0e1b3c4d","character_id":"nell","text":"hi"}`, field: "TURN_ID"},
		{name: "second key differing in case", body: `{` + ids + `,"text":"hi","Text":"dup"}`, field: "Text"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rep := h.on(t).do(http.MethodPost, "/v1/sessions/"+c.SessionID+"/turns", c.Token, tc.body)
			want := `{"error":{"code":"INVALID_REQUEST","message":"The request body is not valid.","details":{"field":"` + tc.field + `"}}}` + "\n"
			if rep.status != http.StatusBadRequest || string(rep.body) != want {
				t.Errorf("got %d %s, want 400 %s", rep.status, rep.body, want)
			}
		})
	}
}

func TestUnknownRouteGetsErrorEnvelope(t *testing.T) {
	h := newHarness(t)
	want := `{"error":{"code":"ROUTE_NOT_FOUND","message":"No such route."}}` + "\n"
	tests := []struct{ name, method, path string }{
		{name: "unknown path", method: http.MethodGet, path: "/v1/nope"},
		{name: "method the route lacks", method: http.MethodPut, path: "/v1/sessions/abc/state"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rep := h.on(t).send(tc.method, tc.path, "", "", nil)
			if rep.status != http.StatusNotFound || rep.header.Get("Content-Type") != "application/json" || string(rep.body) != want {
				t.Errorf("got %d %s %s, want 404 application/json %s", rep.status, rep.header.Get("Content-Type"), rep.body, want)
			}
		})
	}
}

// A page of another site may send a form-like POST without a preflight;
// the server refuses it before creating anything.
func TestCrossSiteRequestThatChangesStateIsRefused(t *testing.T) {
	h := newHarness(t)
	tests := []struct {
		name, method, path string
		header             http.Header
		status             int
	}{
		{name: "create from another site", method: http.MethodPost, path: "/v1/sessions",
			header: http.Header{"Sec-Fetch-Site": {"cross-site"}}, status: http.StatusForbidden},
		{name: "create with a foreign Origin only", method: http.MethodPost, path: "/v1/sessions",
			header: http.Header{"Origin": {"https://elsewhere.example"}}, status: http.StatusForbidden},
		{name: "create from the served client", method: http.MethodPost, path: "/v1/sessions",
			header: http.Header{"Sec-Fetch-Site": {"same-origin"}}, status: http.StatusCreated},
		{name: "health read from another site", method: http.MethodGet, path: "/v1/health",
			header: http.Header{"Sec-Fetch-Site": {"cross-site"}}, status: http.StatusOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rep := h.on(t).send(tc.method, tc.path, "", "", tc.header)
			h.on(t).check(tc.method, tc.path, rep)
			if rep.status != tc.status {
				t.Fatalf("got %d %s, want %d", rep.status, rep.body, tc.status)
			}
			if tc.status == http.StatusForbidden && errorCode(t, rep) != "CROSS_ORIGIN_REQUEST" {
				t.Errorf("code = %s, want CROSS_ORIGIN_REQUEST", errorCode(t, rep))
			}
		})
	}
	var n int
	if err := h.store.AppDB().QueryRow(`SELECT count(*) FROM session`).Scan(&n); err != nil || n != 1 {
		t.Errorf("sessions = %d (%v), want only the one the served client created", n, err)
	}
}
