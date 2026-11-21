package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"unicode/utf8"

	"lorekeep/internal/mind"
	"lorekeep/internal/session"
)

const (
	codeInputTooLong        = "INPUT_TOO_LONG"
	codeCharacterNotPresent = "CHARACTER_NOT_PRESENT"
	codeTurnInProgress      = "TURN_IN_PROGRESS"
	codeTurnIDConflict      = "TURN_ID_CONFLICT"
	// maxTextRunes is TurnRequest.text maxLength in api/openapi.yaml.
	maxTextRunes = 500
	eventError   = "error"
)

var (
	uuidPattern        = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	characterIDPattern = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
)

type turnRequest struct {
	TurnID      string `json:"turn_id"`
	CharacterID string `json:"character_id"`
	Text        string `json:"text"`
}

// createTurn streams the turn as server-sent events. The stream starts with
// the first event, so a turn refused before then still gets a plain JSON
// error with its own status. One turn per session runs at a time.
func (s *server) createTurn(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var req turnRequest
	if !decodeBody(w, r, &req) || !validTurn(w, req) {
		return
	}
	if running, busy := s.running.LoadOrStore(sess.ID(), req.TurnID); busy {
		writeError(w, http.StatusConflict, codeTurnInProgress, "A turn is already running for this session.",
			map[string]any{"turn_id": running})
		return
	}
	defer s.running.Delete(sess.ID())
	stream := &eventStream{w: w}
	in := mind.TurnInput{TurnID: req.TurnID, CharacterID: req.CharacterID, Text: req.Text}
	if _, err := s.Mind.Turn(r.Context(), sess, in, stream.send); err != nil {
		turnFailed(w, r, stream, err)
	}
}

// turnFailed reports err with its own status while nothing was streamed,
// and as an error event once the stream has started.
func turnFailed(w http.ResponseWriter, r *http.Request, stream *eventStream, err error) {
	switch {
	case !stream.started && errors.Is(err, mind.ErrCharacterNotPresent):
		writeError(w, http.StatusConflict, codeCharacterNotPresent, "That character is not here.", nil)
	case !stream.started && errors.Is(err, mind.ErrTurnExists):
		writeError(w, http.StatusConflict, codeTurnIDConflict, "This turn_id was already used in this session.", nil)
	case !stream.started:
		internalError(w, r, err)
	default:
		// Errors name the turn and the failed step, never the player's text.
		slog.ErrorContext(r.Context(), "turn failed mid-stream", "route", r.Pattern, "err", err)
		stream.send(mind.StreamEvent{Type: eventError, Data: errorEnvelope{
			Error: errorBody{Code: codeInternal, Message: "Something went wrong."},
		}})
	}
}

// validTurn checks what decoding cannot: the formats and lengths of
// TurnRequest in api/openapi.yaml.
func validTurn(w http.ResponseWriter, req turnRequest) bool {
	var field string
	switch {
	case !uuidPattern.MatchString(req.TurnID):
		field = "turn_id"
	case !characterIDPattern.MatchString(req.CharacterID):
		field = "character_id"
	case req.Text == "":
		field = "text"
	case utf8.RuneCountInString(req.Text) > maxTextRunes:
		writeError(w, http.StatusBadRequest, codeInputTooLong,
			fmt.Sprintf("Text must be at most %d characters.", maxTextRunes), map[string]any{"max_length": maxTextRunes})
		return false
	default:
		return true
	}
	writeError(w, http.StatusBadRequest, codeInvalidRequest, msgInvalidRequest, map[string]any{"field": field})
	return false
}

type eventStream struct {
	w       http.ResponseWriter
	started bool
}

// send writes ev as one server-sent event and flushes it. A failed write
// means the client left; the request context then stops the turn.
func (s *eventStream) send(ev mind.StreamEvent) {
	if !s.started {
		s.w.Header().Set("Content-Type", "text/event-stream")
		s.w.Header().Set("Cache-Control", "no-store")
		s.w.WriteHeader(http.StatusOK)
		s.started = true
	}
	// Data is one of mind's wire types and always encodes; compact JSON has
	// no newline, so it fits on one data line.
	data, _ := json.Marshal(ev.Data)
	_, _ = fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", ev.Type, data)
	_ = http.NewResponseController(s.w).Flush()
}
