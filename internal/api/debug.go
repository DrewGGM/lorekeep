package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"unicode/utf8"

	"lorekeep/internal/memory"
	"lorekeep/internal/mind"
	"lorekeep/internal/session"
	"lorekeep/internal/world"
)

const (
	modeEval = "eval"
	// clockLock is the name a clock advance holds the session lock under and
	// the turn_id its events carry; it is no UUID, so no turn or action has it.
	clockLock = "debug:clock"
	// maxClockMinutes is DebugClockRequest.minutes maximum in
	// api/openapi.yaml: a week of game time.
	maxClockMinutes = 7 * 24 * 60
	// maxFillerRunes is TurnEval.filler_reply maxLength in api/openapi.yaml.
	maxFillerRunes = 600
	fieldArm       = "arm"
	memoryAll      = "B5"
	// providerOpenAICompat is the hosted provider's name in Deps.Provider.
	providerOpenAICompat = "openaicompat"
	fieldCharacter       = "character"
	fieldName            = "field"
)

// The arm values of evaluation-plan section 6 that a session can be created
// with; the default is B4, K2, F1 on the default start state.
var (
	memoryArms   = []string{"B0", "B1", "B2", "B3", "B4", "B5"}
	boundaryArms = []string{"K0", "K1", "K2"}
	formatArms   = []string{"F0", "F1", "F2"}
)

// arm is SessionArm in api/openapi.yaml: what an eval session runs with.
type arm struct {
	Memory       string `json:"memory"`
	Boundary     string `json:"boundary"`
	ActionFormat string `json:"action_format"`
	Variant      string `json:"variant"`
}

// evalSwitches reads the arm and the seed of an eval session, each part of
// the arm defaulting on its own, and names the field that is not valid.
func (s *server) evalSwitches(req createSessionRequest) (arm, int64, string) {
	a := arm{Memory: "B4", Boundary: "K2", ActionFormat: "F1", Variant: "default"}
	if len(req.Arm) > 0 {
		if key, ok := evalObject(req.Arm, &a); !ok {
			return arm{}, 0, subField(fieldArm, key)
		}
	}
	_, variant := s.World.Variants[a.Variant]
	switch {
	case !s.memoryArmAllowed(a.Memory):
		return arm{}, 0, fieldArm + ".memory"
	case !slices.Contains(boundaryArms, a.Boundary):
		return arm{}, 0, fieldArm + ".boundary"
	case !slices.Contains(formatArms, a.ActionFormat):
		return arm{}, 0, fieldArm + ".action_format"
	case !variant:
		return arm{}, 0, fieldArm + ".variant"
	}
	var seed int64
	if len(req.Seed) > 0 && (isNull(req.Seed) || json.Unmarshal(req.Seed, &seed) != nil) {
		return arm{}, 0, "seed"
	}
	return a, seed, ""
}

// evalObject decodes raw, a JSON object, into v, a pointer to a struct. It
// fails with the key that v lacks or that is null, or with no key when the
// object itself is wrong. The contract has no nullable switch, and
// encoding/json would read null as "keep the default".
func evalObject(raw json.RawMessage, v any) (key string, ok bool) {
	var obj map[string]json.RawMessage
	if isNull(raw) || json.Unmarshal(raw, &obj) != nil {
		return "", false
	}
	var fe fieldError
	if err := checkKeys(raw, v); errors.As(err, &fe) {
		return fe.field, false
	}
	for _, key := range slices.Sorted(maps.Keys(obj)) {
		if isNull(obj[key]) {
			return key, false
		}
	}
	return "", json.Unmarshal(raw, v) == nil
}

// subField names key inside the field parent, or parent itself without one.
func subField(parent, key string) string {
	if key == "" {
		return parent
	}
	return parent + "." + key
}

func isNull(raw json.RawMessage) bool { return string(bytes.TrimSpace(raw)) == "null" }

// memoryArmAllowed reports whether a session may run memory arm m. B5 puts
// the whole stream in the prompt, which only a hosted model's context holds
// (architecture section 8).
func (s *server) memoryArmAllowed(m string) bool {
	return slices.Contains(memoryArms, m) && (m != memoryAll || s.Provider == providerOpenAICompat)
}

// turnEval is TurnEval in api/openapi.yaml.
type turnEval struct {
	FillerReply string `json:"filler_reply"`
}

// turnFiller is the filler reply of a turn in eval mode, checked; in any
// other mode the eval switches are ignored. It reports false once it has
// answered a reply that is not valid.
func (s *server) turnFiller(w http.ResponseWriter, req turnRequest) (string, bool) {
	if s.Mode != modeEval || len(req.Eval) == 0 {
		return "", true
	}
	var ev turnEval
	key, ok := evalObject(req.Eval, &ev)
	if ok && (ev.FillerReply == "" || utf8.RuneCountInString(ev.FillerReply) > maxFillerRunes) {
		key, ok = "filler_reply", false
	}
	if !ok {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, msgInvalidRequest, map[string]any{fieldName: subField("eval", key)})
	}
	return ev.FillerReply, ok
}

// debugRoutes are the evaluation routes (architecture section 12). New adds
// them only in eval mode, so in any other mode they get the very 404 of a
// path the API does not have (FF-17, rule 7 of CONTRIBUTING.md).
func (s *server) debugRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/sessions/{id}/debug/trace", s.withSession(s.debugTrace))
	mux.HandleFunc("GET /v1/sessions/{id}/debug/memories", s.withSession(s.debugMemories))
	mux.HandleFunc("POST /v1/sessions/{id}/debug/clock", s.withSession(s.debugClock))
}

// traceRow is one row of the trace table; its JSON columns pass through.
type traceRow struct {
	TurnID                 string          `json:"turn_id"`
	Seq                    int             `json:"seq"`
	CreatedAt              int64           `json:"created_at"`
	Model                  string          `json:"model"`
	Arm                    json.RawMessage `json:"arm"`
	PromptVersion          string          `json:"prompt_version"`
	GuardMS                int64           `json:"t_guard_ms"`
	EmbedMS                int64           `json:"t_embed_ms"`
	RetrieveMS             int64           `json:"t_retrieve_ms"`
	DecideMS               int64           `json:"t_decide_ms"`
	EngineMS               int64           `json:"t_engine_ms"`
	TTFTMS                 int64           `json:"t_ttft_ms"`
	SpeakMS                int64           `json:"t_speak_ms"`
	TotalMS                int64           `json:"t_total_ms"`
	PromptTokensDecide     int             `json:"prompt_tokens_decide"`
	PromptTokensSpeak      int             `json:"prompt_tokens_speak"`
	CompletionTokensDecide int             `json:"completion_tokens_decide"`
	CompletionTokensSpeak  int             `json:"completion_tokens_speak"`
	Proposals              int             `json:"proposals"`
	Rejections             json.RawMessage `json:"rejections"`
	RetrievedMemoryIDs     json.RawMessage `json:"retrieved_memory_ids"`
	RetrievedLoreIDs       json.RawMessage `json:"retrieved_lore_ids"`
	GuardIncidents         json.RawMessage `json:"guard_incidents"`
	Status                 string          `json:"status"`
	Filler                 bool            `json:"filler"`
}

func (s *server) debugTrace(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	turns, err := s.readTrace(r.Context(), sess.ID())
	if err != nil {
		internalError(w, r, fmt.Errorf("debug trace %s: %w", sess.ID(), err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"turns": turns})
}

func (s *server) readTrace(ctx context.Context, sessionID string) ([]traceRow, error) {
	rows, err := s.Store.AppDB().QueryContext(ctx, `SELECT turn_id, seq, created_at, model, arm,
		prompt_version, t_guard_ms, t_embed_ms, t_retrieve_ms, t_decide_ms, t_engine_ms, t_ttft_ms, t_speak_ms,
		t_total_ms, prompt_tokens_decide, prompt_tokens_speak, completion_tokens_decide, completion_tokens_speak,
		proposals, rejections, retrieved_memory_ids, retrieved_lore_ids, guard_incidents, status, filler
		FROM trace WHERE session_id = ? ORDER BY seq`, sessionID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	turns := []traceRow{}
	for rows.Next() {
		var t traceRow
		var arm, rejections, memIDs, loreIDs, incidents string
		if err := rows.Scan(&t.TurnID, &t.Seq, &t.CreatedAt, &t.Model, &arm, &t.PromptVersion, &t.GuardMS,
			&t.EmbedMS, &t.RetrieveMS, &t.DecideMS, &t.EngineMS, &t.TTFTMS, &t.SpeakMS, &t.TotalMS,
			&t.PromptTokensDecide, &t.PromptTokensSpeak, &t.CompletionTokensDecide, &t.CompletionTokensSpeak,
			&t.Proposals, &rejections, &memIDs, &loreIDs, &incidents, &t.Status, &t.Filler); err != nil {
			return nil, err
		}
		t.Arm, t.Rejections, t.RetrievedMemoryIDs = json.RawMessage(arm), json.RawMessage(rejections), json.RawMessage(memIDs)
		t.RetrievedLoreIDs, t.GuardIncidents = json.RawMessage(loreIDs), json.RawMessage(incidents)
		turns = append(turns, t)
	}
	return turns, rows.Err()
}

type memoryRow struct {
	ID               int64  `json:"id"`
	Kind             string `json:"kind"`
	Text             string `json:"text"`
	Importance       int    `json:"importance"`
	CreatedMinute    int    `json:"created_minute"`
	LastAccessMinute int    `json:"last_access_minute"`
	SourceEventID    int64  `json:"source_event_id,omitempty"`
	Embedded         bool   `json:"embedded"`
	Reflected        bool   `json:"reflected"`
}

func (s *server) debugMemories(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	who := r.URL.Query().Get(fieldCharacter)
	if _, ok := s.World.Characters[world.EntityID(who)]; !ok {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "A character of the world is required.",
			map[string]any{fieldName: fieldCharacter})
		return
	}
	var stream []memory.Memory
	err := sess.Tx(r.Context(), func(tx *sql.Tx) error {
		var err error
		stream, err = memory.Load(tx, who)
		return err
	})
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := make([]memoryRow, len(stream))
	for i, m := range stream {
		out[i] = memoryRow{
			ID: m.ID, Kind: string(m.Kind), Text: m.Text, Importance: m.Importance, CreatedMinute: m.CreatedMinute,
			LastAccessMinute: m.LastAccessMinute, SourceEventID: m.SourceEventID, Embedded: m.Embedding != nil,
			Reflected: m.Reflected,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{fieldCharacter: who, "memories": out})
}

type clockRequest struct {
	Minutes int `json:"minutes"`
}

// debugClock advances the game clock as a wait does, with the schedules,
// triggers and observations of every block it crosses, under the session
// lock that turns and actions share.
func (s *server) debugClock(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var req clockRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Minutes < 1 || req.Minutes > maxClockMinutes {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, msgInvalidRequest, map[string]any{fieldName: "minutes"})
		return
	}
	_, err := sess.BeginTurn(r.Context(), clockLock, "")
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
	var view world.View
	err = sess.Tx(r.Context(), func(tx *sql.Tx) (err error) {
		view, err = s.advanceClock(tx, req.Minutes)
		return err
	})
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *server) advanceClock(tx *sql.Tx, minutes int) (world.View, error) {
	start, err := mind.LoadState(tx, s.World)
	if err != nil {
		return world.View{}, err
	}
	next, events := world.Tick(start, minutes)
	if err := mind.SaveState(tx, next, events, clockLock); err != nil {
		return world.View{}, err
	}
	for _, st := range steps(start, next, events) {
		if err := mind.Observe(tx, st.state, st.events, s.aliases); err != nil {
			return world.View{}, err
		}
	}
	return world.Visible(next, world.Player), nil
}
