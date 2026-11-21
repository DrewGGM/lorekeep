package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"lorekeep/internal/mind"
	"lorekeep/internal/session"
	"lorekeep/internal/world"
)

type createSessionResponse struct {
	SessionID string     `json:"session_id"`
	Token     string     `json:"token"`
	State     world.View `json:"state"`
}

func (s *server) createSession(w http.ResponseWriter, r *http.Request) {
	// No options yet: any field is unknown and rejected.
	var req struct{}
	if !decodeBody(w, r, &req) {
		return
	}
	ctx := r.Context()
	sess, token, err := s.Store.Create(ctx, session.CreateOpts{Mode: s.Mode, WorldHash: s.World.ContentHash})
	if err != nil {
		internalError(w, r, err)
		return
	}
	state := world.NewState(s.World)
	err = sess.Tx(ctx, func(tx *sql.Tx) error { return mind.SaveState(tx, state, nil, "") })
	if err != nil {
		internalError(w, r, errors.Join(err, s.Store.Delete(ctx, sess.ID())))
		return
	}
	writeJSON(w, http.StatusCreated, createSessionResponse{
		SessionID: sess.ID(), Token: token, State: world.Visible(state, world.Player),
	})
}

func (s *server) getState(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var state world.State
	err := sess.Tx(r.Context(), func(tx *sql.Tx) error {
		var err error
		state, err = mind.LoadState(tx, s.World)
		return err
	})
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, world.Visible(state, world.Player))
}

func (s *server) deleteSession(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	err := s.Store.Delete(r.Context(), sess.ID())
	if errors.Is(err, session.ErrNotFound) {
		// Deleted by a concurrent request after this one opened it.
		writeSessionNotFound(w)
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// withSession denies by default: the handler runs only with a bearer token
// that opens the session named in the path. A wrong token and a missing
// session get the same 404, so identifiers cannot be probed (AB-5).
func (s *server) withSession(h func(http.ResponseWriter, *http.Request, *session.Session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerToken(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, codeUnauthorized, "A bearer token is required.", nil)
			return
		}
		sess, err := s.Store.Open(r.Context(), r.PathValue("id"), token)
		if errors.Is(err, session.ErrNotFound) {
			writeSessionNotFound(w)
			return
		}
		if err != nil {
			internalError(w, r, err)
			return
		}
		h(w, r, sess)
	}
}

func writeSessionNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, codeSessionNotFound, "Session not found.", nil)
}

func bearerToken(r *http.Request) (string, bool) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	return token, ok && strings.EqualFold(scheme, "Bearer") && token != ""
}
