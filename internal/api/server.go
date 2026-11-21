// Package api is the HTTP transport: routing, input validation at the
// boundary and the single error envelope. It never sets CORS headers, so a
// browser only lets the client served from the same origin read responses.
package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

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
}

// New returns the handler for every /v1 route.
func New(d Deps) http.Handler {
	s := &server{Deps: d}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/sessions", s.createSession)
	mux.HandleFunc("GET /v1/sessions/{id}/state", s.withSession(s.getState))
	mux.HandleFunc("DELETE /v1/sessions/{id}", s.withSession(s.deleteSession))
	mux.HandleFunc("POST /v1/sessions/{id}/turns", s.withSession(s.createTurn))
	mux.HandleFunc("GET /v1/health", s.health)
	return mux
}

// health reports the circuit as closed: no provider tracks failed calls yet
// (the breaker arrives with T-041).
func (s *server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"provider": map[string]string{"name": s.Provider, "circuit": "closed"},
	})
}

// decodeBody reads a JSON body of at most maxBodyBytes into v. It rejects
// unknown fields, wrong types, trailing data and oversized bodies with
// INVALID_REQUEST and reports false. An empty body leaves v unchanged.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if errors.Is(err, io.EOF) {
		return true
	}
	if err == nil {
		// Reading on also hits the size limit when it sits past the value.
		var extra json.RawMessage
		if err = dec.Decode(&extra); errors.Is(err, io.EOF) {
			return true
		}
		if err == nil {
			err = errTrailingData
		}
	}
	writeError(w, http.StatusBadRequest, codeInvalidRequest, msgInvalidRequest, bodyErrorDetails(err))
	return false
}
