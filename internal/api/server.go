// Package api is the HTTP transport: routing, input validation at the
// boundary and the single error envelope. It never sets CORS headers, so a
// browser only lets the client served from the same origin read responses.
package api

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"lorekeep/internal/mind"
	"lorekeep/internal/session"
	"lorekeep/internal/world"
)

// maxBodyBytes caps every request body (security baseline section 9).
const maxBodyBytes = 8 << 10

var errTrailingData = errors.New("data after the JSON value")

// Deps is what the handlers need. Mode is the LOREKEEP_MODE value recorded
// with each session; Provider is the model provider name /v1/health reports;
// Mind runs the turns.
type Deps struct {
	Store    *session.Store
	World    *world.Definition
	Mode     string
	Provider string
	Mind     *mind.Mind
}

type server struct {
	Deps
	// aliases name the world's entities for the observations of player
	// actions.
	aliases mind.Aliases
}

// New returns the handler for every /v1 route. A request with a method or
// path the API does not have still gets the error envelope. Cross-site
// requests that change something are refused: without CORS a foreign page
// cannot read the reply, but a form-like POST would still create sessions.
func New(d Deps) http.Handler {
	s := &server{Deps: d, aliases: mind.NewAliases(d.World)}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/sessions", s.createSession)
	mux.HandleFunc("GET /v1/sessions/{id}/state", s.withSession(s.getState))
	mux.HandleFunc("DELETE /v1/sessions/{id}", s.withSession(s.deleteSession))
	mux.HandleFunc("POST /v1/sessions/{id}/actions", s.withSession(s.createAction))
	mux.HandleFunc("POST /v1/sessions/{id}/turns", s.withSession(s.createTurn))
	mux.HandleFunc("GET /v1/sessions/{id}/turns/{turn_id}", s.withSession(s.getTurn))
	mux.HandleFunc("GET /v1/health", s.health)
	if d.Mode == modeEval {
		s.debugRoutes(mux)
	}
	mux.HandleFunc("/v1/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, codeRouteNotFound, "No such route.", nil)
	})
	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusForbidden, codeCrossOrigin, "Cross-site requests are not allowed.", nil)
	}))
	return cop.Handler(mux)
}

// health reports the circuit as closed: the openaicompat adapter keeps one,
// but it is not reported here until T-067 (Q-37).
func (s *server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"provider": map[string]string{"name": s.Provider, "circuit": "closed"},
	})
}

// decodeBody reads a JSON body of at most maxBodyBytes into v, a pointer to
// a struct. It rejects keys that are not exactly a field name of v, wrong
// types, trailing data and oversized bodies with INVALID_REQUEST and
// reports false. An empty body leaves v unchanged.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	var raw json.RawMessage
	err := dec.Decode(&raw)
	if errors.Is(err, io.EOF) {
		return true
	}
	if err == nil {
		// Reading on also hits the size limit when it sits past the value.
		var extra json.RawMessage
		if err = dec.Decode(&extra); err == nil {
			err = errTrailingData
		} else if errors.Is(err, io.EOF) {
			err = checkKeys(raw, v)
		}
	}
	if err == nil {
		err = json.Unmarshal(raw, v)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, msgInvalidRequest, bodyErrorDetails(err))
		return false
	}
	return true
}

// fieldError names a body key the contract does not allow.
type fieldError struct{ field string }

func (e fieldError) Error() string { return "unknown field " + e.field }

// checkKeys refuses any key of the object raw that is not exactly the JSON
// name of a field of *v. encoding/json would match "TEXT" to "text", while
// the contract allows only the exact name, so the check cannot be left to
// the decoder. A raw that is not an object is left to Unmarshal to report.
func checkKeys(raw json.RawMessage, v any) error {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	t := reflect.TypeOf(v).Elem()
	names := make(map[string]bool, t.NumField())
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		names[name] = true
	}
	for _, key := range slices.Sorted(maps.Keys(obj)) {
		if !names[key] {
			return fieldError{field: key}
		}
	}
	return nil
}
