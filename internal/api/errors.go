package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
)

// Error codes of api/openapi.yaml used so far.
const (
	codeInvalidRequest  = "INVALID_REQUEST"
	codeUnauthorized    = "UNAUTHORIZED"
	codeSessionNotFound = "SESSION_NOT_FOUND"
	codeRouteNotFound   = "ROUTE_NOT_FOUND"
	codeCrossOrigin     = "CROSS_ORIGIN_REQUEST"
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

// bodyErrorDetails names the offending field or limit when the error says
// which; syntax errors carry no details.
func bodyErrorDetails(err error) map[string]any {
	var typeErr *json.UnmarshalTypeError
	var sizeErr *http.MaxBytesError
	var keyErr fieldError
	switch {
	case errors.As(err, &sizeErr):
		return map[string]any{"max_bytes": sizeErr.Limit}
	case errors.As(err, &keyErr):
		return map[string]any{"field": keyErr.field}
	case errors.As(err, &typeErr) && typeErr.Field != "":
		return map[string]any{"field": typeErr.Field}
	}
	return nil
}
