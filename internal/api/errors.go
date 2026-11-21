package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
)

// Error codes of api/openapi.yaml used so far.
const (
	codeInvalidRequest  = "INVALID_REQUEST"
	codeUnauthorized    = "UNAUTHORIZED"
	codeSessionNotFound = "SESSION_NOT_FOUND"
	codeInternal        = "INTERNAL_ERROR"
)

const msgInvalidRequest = "The request body is not valid."

type errorEnvelope struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

// writeError writes the single error envelope of the API.
func writeError(w http.ResponseWriter, status int, code, msg string, details map[string]any) {
	writeJSON(w, status, errorEnvelope{Error: errorBody{Code: code, Message: msg, Details: details}})
}

// internalError logs err and answers 500 without any detail, so stack
// traces, file paths and SQL never reach the client.
func internalError(w http.ResponseWriter, r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "request failed", "method", r.Method, "route", r.Pattern, "err", err)
	writeError(w, http.StatusInternalServerError, codeInternal, "Something went wrong.", nil)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// The values are the API's own types and always encode; a write error
	// means the client went away and there is no one left to tell.
	_ = json.NewEncoder(w).Encode(v)
}

// bodyErrorDetails names the offending field or limit when the decoder says
// which; other syntax errors carry no details.
func bodyErrorDetails(err error) map[string]any {
	var typeErr *json.UnmarshalTypeError
	var sizeErr *http.MaxBytesError
	switch {
	case errors.As(err, &sizeErr):
		return map[string]any{"max_bytes": sizeErr.Limit}
	case errors.As(err, &typeErr) && typeErr.Field != "":
		return map[string]any{"field": typeErr.Field}
	}
	// encoding/json reports an unknown field only in the message.
	if quoted, ok := strings.CutPrefix(err.Error(), `json: unknown field `); ok {
		if field, err := strconv.Unquote(quoted); err == nil {
			return map[string]any{"field": field}
		}
	}
	return nil
}
