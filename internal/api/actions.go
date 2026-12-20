package api

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"lorekeep/internal/mind"
	"lorekeep/internal/session"
	"lorekeep/internal/world"
)

const (
	codeActionRejected = "ACTION_REJECTED"
	headerIdempotency  = "Idempotency-Key"
	// actionPrefix marks what belongs to a player action where turns are
	// stored too: the turn_id of its world events, and the name it holds
	// the session lock under.
	actionPrefix    = "act:"
	evBlockStarted  = "block_started"
	evDeparted      = "departed"
	evArrived       = "arrived"
	msgKeyConflict  = "This Idempotency-Key was already used with a different body."
	fieldActionType = "type"
)

// playerActions are the actions of the catalog a player sends with a button
// (FR-3); the others are for characters.
var playerActions = []string{"move_to", "take_item", "give_item", "wait"}

// actionRequest is ActionRequest in api/openapi.yaml.
type actionRequest struct {
	Type    string `json:"type"`
	PlaceID string `json:"place_id,omitempty"`
	ItemID  string `json:"item_id,omitempty"`
	To      string `json:"to,omitempty"`
	Blocks  int    `json:"blocks,omitempty"`
}

// actionResult is ActionResult in api/openapi.yaml.
type actionResult struct {
	Applied actionRequest `json:"applied"`
	Events  []eventBody   `json:"events"`
	State   world.View    `json:"state"`
}

// eventBody is WorldEvent in api/openapi.yaml.
type eventBody struct {
	Type    string            `json:"type"`
	Actor   string            `json:"actor,omitempty"`
	Place   string            `json:"place,omitempty"`
	Minute  int               `json:"minute"`
	Payload map[string]string `json:"payload,omitempty"`
}

// createAction applies a player action with the engine. The Idempotency-Key
// makes it run once: a repeat with the same body gets the stored reply,
// refusal included, and with another body TURN_ID_CONFLICT. Actions and
// turns of a session take the same lock, so neither overwrites the state
// the other is changing (architecture section 12).
func (s *server) createAction(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	// Lowered, so the same UUID in either case is the same key.
	key := strings.ToLower(r.Header.Get(headerIdempotency))
	if !uuidPattern.MatchString(key) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "An Idempotency-Key UUID is required.",
			map[string]any{"field": headerIdempotency})
		return
	}
	var req actionRequest
	if !decodeBody(w, r, &req) || !validAction(w, req) {
		return
	}
	// No turn is ever stored under the prefix, so BeginTurn only takes the
	// lock here; the action's own record is checked below, under it.
	_, err := sess.BeginTurn(r.Context(), actionPrefix+key, "")
	var busy session.TurnInProgressError
	switch {
	case errors.As(err, &busy):
		sessionBusy(w, busy)
		return
	case err != nil:
		internalError(w, r, err)
		return
	}
	defer sess.EndTurn()
	var row session.ActionRow
	err = sess.Tx(r.Context(), func(tx *sql.Tx) error {
		var err error
		row, err = s.runAction(tx, key, req)
		return err
	})
	switch {
	case errors.Is(err, session.ErrTurnIDConflict):
		writeError(w, http.StatusConflict, codeTurnIDConflict, msgKeyConflict, nil)
	case err != nil:
		internalError(w, r, err)
	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(row.Status)
		_, _ = w.Write([]byte(row.Response))
	}
}

// runAction returns the stored reply to key, or applies req and stores the
// reply. Applying and storing share tx, so an action is never applied
// without its record.
func (s *server) runAction(tx *sql.Tx, key string, req actionRequest) (session.ActionRow, error) {
	// A struct of strings and an int always marshals.
	body, _ := json.Marshal(req)
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	stored, found, err := session.GetAction(tx, key)
	switch {
	case err != nil:
		return session.ActionRow{}, err
	case found && stored.BodyHash != hash:
		return session.ActionRow{}, session.ErrTurnIDConflict
	case found:
		return stored, nil
	}
	start, err := mind.LoadState(tx, s.World)
	if err != nil {
		return session.ActionRow{}, err
	}
	status, reply, err := s.apply(tx, start, key, req)
	if err != nil {
		return session.ActionRow{}, err
	}
	// The reply types are plain data and always marshal.
	response, _ := json.Marshal(reply)
	row := session.ActionRow{Key: key, BodyHash: hash, Status: status, Response: string(response)}
	return row, session.SaveAction(tx, row)
}

// apply runs req with the engine. A refusal changes nothing and is
// ACTION_REJECTED with the engine's code; an applied action is saved with
// its events, which the characters who see them remember.
func (s *server) apply(tx *sql.Tx, start world.State, key string, req actionRequest) (int, any, error) {
	next, events, rej := world.Apply(start, world.Action{
		Type: world.ActionType(req.Type), Actor: world.Player, Place: world.PlaceID(req.PlaceID),
		Item: world.ItemID(req.ItemID), To: world.EntityID(req.To), Blocks: req.Blocks,
	})
	if rej != nil {
		details := map[string]any{"code": rej.Code}
		if rej.Precondition != "" {
			details["precondition"] = rej.Precondition
		}
		return http.StatusConflict, errorEnvelope{Error: errorBody{
			Code: codeActionRejected, Message: "The action did not happen.", Details: details,
		}}, nil
	}
	if err := mind.SaveState(tx, next, events, actionPrefix+key); err != nil {
		return 0, nil, err
	}
	seen := []eventBody{}
	for _, st := range steps(start, next, events) {
		if err := mind.Observe(tx, st.state, st.events, s.aliases); err != nil {
			return 0, nil, err
		}
		seen = append(seen, playerSees(st)...)
	}
	return http.StatusOK, actionResult{Applied: req, Events: seen, State: world.Visible(next, world.Player)}, nil
}

// step is a stretch of an action's events and the state right after it.
type step struct {
	state  world.State
	events []world.Event
}

// steps cuts events at each block boundary, so each stretch is observed
// with the positions of its own moment (Q-20): a wait crosses one or two
// boundaries, and at each the characters move. The state after a boundary's
// stretch is the clock run from start to that boundary, which the engine
// computes the same way every time. The stretch before the first boundary
// is the action itself; only wait and the debug clock reach a boundary, and
// neither changes anything before it, so that stretch ends in start.
func steps(start, end world.State, events []world.Event) []step {
	first := slices.IndexFunc(events, func(e world.Event) bool { return e.Type == evBlockStarted })
	if first < 0 {
		return []step{{state: end, events: events}}
	}
	out := []step{{state: start, events: events[:first]}}
	for i := first; i < len(events); {
		j := i + 1
		for j < len(events) && events[j].Type != evBlockStarted {
			j++
		}
		at, _ := world.Tick(start, events[i].Minute-start.Minute)
		out = append(out, step{state: at, events: events[i:j]})
		i = j
	}
	return out
}

// playerSees is what the player perceives of a step: what the player did,
// what happened where the player is, and the tide bell that marks each new
// block. Someone else's coming and going is seen without where they went
// or came from, which the player cannot see from here.
func playerSees(st step) []eventBody {
	var out []eventBody
	for _, e := range st.events {
		if e.Actor != world.Player && e.Type != evBlockStarted &&
			!slices.Contains(world.Perceivers(st.state, e), world.Player) {
			continue
		}
		payload := e.Payload
		if e.Actor != world.Player && (e.Type == evDeparted || e.Type == evArrived) {
			payload = nil
		}
		out = append(out, eventBody{
			Type: string(e.Type), Actor: string(e.Actor), Place: string(e.Place), Minute: e.Minute, Payload: payload,
		})
	}
	return out
}

// validAction checks what decoding cannot: that the type is one a player
// may send, and that each identifier given has the form of one, which also
// bounds what a stored reply echoes. The engine judges whether they exist.
func validAction(w http.ResponseWriter, req actionRequest) bool {
	field := ""
	switch {
	case !slices.Contains(playerActions, req.Type):
		field = fieldActionType
	case req.PlaceID != "" && !characterIDPattern.MatchString(req.PlaceID):
		field = "place_id"
	case req.ItemID != "" && !characterIDPattern.MatchString(req.ItemID):
		field = "item_id"
	case req.To != "" && !characterIDPattern.MatchString(req.To):
		field = "to"
	default:
		return true
	}
	writeError(w, http.StatusBadRequest, codeInvalidRequest, msgInvalidRequest, map[string]any{"field": field})
	return false
}
