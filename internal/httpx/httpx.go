// Package httpx holds the HTTP helpers the handlers share: the JSON and error writers and the query parsers.
package httpx

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
)

// ErrBodyTooLarge is returned for a body over the handler's limit.
var errBodyTooLarge = errors.New("request body too large")

// StatusError is an error that carries its HTTP status and, when it stands for a sentinel, unwraps to it.
type StatusError struct {
	Code    int
	Message string
	cause   error
}

func (e *StatusError) Error() string { return e.Message }

// Unwrap returns the sentinel the error stands for, when there is one.
func (e *StatusError) Unwrap() error { return e.cause }

// StatusCodeOf returns the status an error carries, when it carries one.
func StatusCodeOf(err error) (int, bool) {
	if se, ok := errors.AsType[*StatusError](err); ok {
		return se.Code, true
	}
	return 0, false
}

// WriteJSON serialises v as JSON with the given status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// WriteError writes the error body {"detail": ...} with the status.
func WriteError(w http.ResponseWriter, status int, detail string) {
	WriteJSON(w, status, map[string]string{"detail": detail})
}

// NoStore is the JSON doors' middleware: an answer of the API is never kept by a browser, and a token's one-time plaintext rides one.
// It sets X-Content-Type-Options: nosniff and Cache-Control: no-store before the next handler writes; the next's own Cache-Control, if any, stands.
func NoStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// ReadJSON decodes a JSON request body into dst. An empty or malformed body is a 422 StatusError, an oversized one a 413.
func ReadJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<20))
	if err := dec.Decode(dst); err != nil {
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			return &StatusError{Code: http.StatusRequestEntityTooLarge, Message: errBodyTooLarge.Error(), cause: errBodyTooLarge}
		}
		return &StatusError{Code: http.StatusUnprocessableEntity, Message: "invalid body"}
	}
	return nil
}

// QueryInt reads an integer query parameter; empty or unparseable falls back to def.
func QueryInt(r *http.Request, key string, def int) int {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}
