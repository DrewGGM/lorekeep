package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"lorekeep/internal/mind"
	"lorekeep/internal/session"
)

const (
	codeInputTooLong        = "INPUT_TOO_LONG"
	codeCharacterNotPresent = "CHARACTER_NOT_PRESENT"
	codeTurnInProgress      = "TURN_IN_PROGRESS"
	codeTurnIDConflict      = "TURN_ID_CONFLICT"
	codeTurnNotFound        = "TURN_NOT_FOUND"
	// fieldTurnID is the name of the turn identifier in bodies, paths and
	// error details.
	fieldTurnID       = "turn_id"
	msgTurnIDConflict = "This turn_id was already used with a different body."
	// maxTextRunes is TurnRequest.text maxLength in api/openapi.yaml.
	maxTextRunes = 500
	eventError   = "error"
)

var (
	uuidPattern        = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	characterIDPattern = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
)

// turnRequest holds the evaluation switches raw, like createSessionRequest.
type turnRequest struct {
	TurnID      string          `json:"turn_id"`
	CharacterID string          `json:"character_id"`
	Text        string          `json:"text"`
	Eval        json.RawMessage `json:"eval"`
}

// createTurn streams the turn as server-sent events. The stream starts with
// the first event, so a turn refused before then still gets a plain JSON
// error with its own status. One turn per session runs at a time, and a
// turn_id runs once: a repeat with the same body gets the stored result as
// JSON, with another body TURN_ID_CONFLICT (architecture section 12).
func (s *server) createTurn(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var req turnRequest
	if !decodeBody(w, r, &req) || !validTurn(w, req) {
		return
	}
	filler, ok := s.turnFiller(w, req)
	if !ok {
		return
	}
	// A turn reads the state when it starts and writes it back whole, so a
	// second turn of the session at the same time would lose one of the two.
	stored, err := sess.BeginTurn(r.Context(), req.TurnID, session.BodyHash(req.CharacterID, req.Text))
	var busy session.TurnInProgressError
	switch {
	case errors.As(err, &busy):
		sessionBusy(w, busy)
		return
	case errors.Is(err, session.ErrTurnIDConflict):
		writeError(w, http.StatusConflict, codeTurnIDConflict, msgTurnIDConflict, nil)
		return
	case err != nil:
		internalError(w, r, err)
		return
	case stored != nil:
		writeJSON(w, http.StatusOK, turnResult(*stored))
		return
	}
	defer sess.EndTurn()
	stream := &eventStream{w: w}
	in := mind.TurnInput{TurnID: req.TurnID, CharacterID: req.CharacterID, Text: req.Text, FillerReply: filler}
	if _, err := s.Mind.Turn(r.Context(), sess, in, stream.send); err != nil {
		turnFailed(w, r, stream, err)
	}
}

// sessionBusy answers a request that found the session lock taken. A turn is
// named by its turn_id; an action and the debug clock hold the lock under a
// name that is no turn, so it is not given.
func sessionBusy(w http.ResponseWriter, busy session.TurnInProgressError) {
	if busy.Running == clockLock {
		writeError(w, http.StatusConflict, codeTurnInProgress, "The clock is being advanced for this session.", nil)
		return
	}
	if strings.HasPrefix(busy.Running, actionPrefix) {
		writeError(w, http.StatusConflict, codeTurnInProgress, "An action is being applied for this session.", nil)
		return
	}
	writeError(w, http.StatusConflict, codeTurnInProgress, "A turn is already running for this session.",
		map[string]any{fieldTurnID: busy.Running})
}

// turnFailed reports err with its own status while nothing was streamed,
// and as an error event once the stream has started.
func turnFailed(w http.ResponseWriter, r *http.Request, stream *eventStream, err error) {
	switch {
	case !stream.started && errors.Is(err, mind.ErrCharacterNotPresent):
		writeError(w, http.StatusConflict, codeCharacterNotPresent, "That character is not here.", nil)
	// BeginTurn already refused a used turn_id under the session lock, so
	// mind's own check is a backstop that the API maps the same way.
	case !stream.started && errors.Is(err, mind.ErrTurnExists):
		writeError(w, http.StatusConflict, codeTurnIDConflict, msgTurnIDConflict, nil)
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

// getTurn returns a stored turn, whether it finished, failed or still runs.
func (s *server) getTurn(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	row, found, err := sess.Turn(r.Context(), r.PathValue(fieldTurnID))
	switch {
	case err != nil:
		internalError(w, r, err)
	case !found:
		writeError(w, http.StatusNotFound, codeTurnNotFound, "Turn not found.", nil)
	default:
		writeJSON(w, http.StatusOK, turnResult(row))
	}
}

// turnResultBody is TurnResult in api/openapi.yaml.
type turnResultBody struct {
	TurnID      string          `json:"turn_id"`
	Seq         int             `json:"seq"`
	CharacterID string          `json:"character_id"`
	Status      string          `json:"status"`
	Decision    json.RawMessage `json:"decision,omitempty"`
	Speech      string          `json:"speech,omitempty"`
}

// turnResult is the wire form of a stored turn. The decision column holds
// the JSON mind wrote, which is already the contract's Decision.
func turnResult(t session.TurnRow) turnResultBody {
	return turnResultBody{
		TurnID: t.ID, Seq: t.Seq, CharacterID: t.CharacterID, Status: t.Status,
		Decision: json.RawMessage(t.Decision), Speech: t.Speech,
	}
}

// validTurn checks what decoding cannot: the formats and lengths of
// TurnRequest in api/openapi.yaml.
func validTurn(w http.ResponseWriter, req turnRequest) bool {
	var field string
	switch {
	case !uuidPattern.MatchString(req.TurnID):
		field = fieldTurnID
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
