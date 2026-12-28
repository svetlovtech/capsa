package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// maxBody is the body limit of ReadJSON.
const maxBody = 4 << 20

const msgInvalidBody = "invalid body"

// sized is a JSON object of exactly maxBody+n bytes.
func sized(n int) string {
	return `{"k":"` + strings.Repeat("x", maxBody-8+n) + `"}`
}

// request wraps a body in a request.
func request(body string) *http.Request {
	return httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
}

// payload is a struct with tags, as the handlers' types are.
type payload struct {
	Title string `json:"title"`
}

// body is the destination of ReadJSON in these tests.
type body struct {
	N int    `json:"n"`
	S string `json:"s"`
	K string `json:"k"`
}

func TestStatusErrorUnwrap(t *testing.T) {
	tooLarge := &StatusError{Code: http.StatusRequestEntityTooLarge, Message: errBodyTooLarge.Error(), cause: errBodyTooLarge}
	assert.Equal(t, "request body too large", tooLarge.Error())
	require.ErrorIs(t, tooLarge, errBodyTooLarge, "the sentinel stays reachable through the chain")

	malformed := &StatusError{Code: http.StatusUnprocessableEntity, Message: msgInvalidBody}
	assert.Equal(t, msgInvalidBody, malformed.Error())
	require.NoError(t, errors.Unwrap(malformed), "a malformed body stands for no sentinel")
}

func TestStatusCodeOf(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
		ok   bool
	}{
		{"no error", nil, 0, false},
		{"a plain error", errors.New("plain"), 0, false},
		{"a status error", &StatusError{Code: http.StatusTeapot, Message: "teapot"}, http.StatusTeapot, true},
		{"a wrapped status error", fmt.Errorf("create bundle: %w", &StatusError{Code: http.StatusNotFound, Message: "no such bundle"}), http.StatusNotFound, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := StatusCodeOf(tt.err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.ok, ok)
		})
	}
}

func TestWriteJSON(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"an object", map[string]any{"id": "a1", "ok": true}, `{"id":"a1","ok":true}`},
		{"a struct, through its tags", payload{Title: "Ops"}, `{"title":"Ops"}`},
		{"a list", []int{1, 2}, `[1,2]`},
		{"nothing", nil, `null`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			WriteJSON(rec, http.StatusCreated, tt.value)
			assert.Equal(t, http.StatusCreated, rec.Code)
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			assert.JSONEq(t, tt.want, rec.Body.String())
		})
	}
}

func TestWriteError(t *testing.T) {
	tests := []struct {
		name   string
		status int
		detail string
	}{
		{"not found", http.StatusNotFound, "no such bundle"},
		{"quoted text", http.StatusForbidden, `this token (reader) has no "write" scope`},
		{"non-ascii text", http.StatusUnprocessableEntity, "недопустимое тело"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			WriteError(rec, tt.status, tt.detail)
			assert.Equal(t, tt.status, rec.Code)
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			want, err := json.Marshal(map[string]string{"detail": tt.detail})
			require.NoError(t, err)
			assert.JSONEq(t, string(want), rec.Body.String())
		})
	}
}

func TestReadJSON(t *testing.T) {
	t.Run("a valid body", func(t *testing.T) {
		var dst body
		require.NoError(t, ReadJSON(request(`{"n": 7, "s": "text"}`), &dst))
		assert.Equal(t, body{N: 7, S: "text"}, dst)
	})

	t.Run("a body of exactly the limit", func(t *testing.T) {
		var dst body
		require.NoError(t, ReadJSON(request(sized(0)), &dst))
		assert.Len(t, dst.K, maxBody-8)
	})

	tests := []struct {
		name    string
		body    string
		want    int
		message string
	}{
		{"an empty body", "", http.StatusUnprocessableEntity, msgInvalidBody},
		{"whitespace only", " \n", http.StatusUnprocessableEntity, msgInvalidBody},
		{"a malformed body", `{"n":`, http.StatusUnprocessableEntity, msgInvalidBody},
		{"a number where text is", `{"s": 7}`, http.StatusUnprocessableEntity, msgInvalidBody},
		{"one byte over the limit", sized(1), http.StatusRequestEntityTooLarge, errBodyTooLarge.Error()},
		{"far over the limit", sized(1 << 20), http.StatusRequestEntityTooLarge, errBodyTooLarge.Error()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var dst body
			err := ReadJSON(request(tt.body), &dst)
			require.Error(t, err)
			code, ok := StatusCodeOf(err)
			assert.True(t, ok)
			assert.Equal(t, tt.want, code)
			var se *StatusError
			require.ErrorAs(t, err, &se)
			assert.Equal(t, tt.want, se.Code)
			assert.Equal(t, tt.message, se.Message)
			assert.Equal(t, tt.message, err.Error())
		})
	}
}

func TestQueryInt(t *testing.T) {
	tests := []struct {
		name  string
		query string
		def   int
		want  int
	}{
		{"no parameter", "", 8, 8},
		{"empty", "limit=", 8, 8},
		{"a number", "limit=25", 8, 25},
		{"zero is a value, not the default", "limit=0", 8, 0},
		{"negative", "limit=-1", 8, -1},
		{"leading zeros", "limit=007", 8, 7},
		{"garbage", "limit=abc", 8, 8},
		{"a float", "limit=1.5", 8, 8},
		{"padded with a space", "limit=%2010", 8, 8},
		{"too large for an int", "limit=99999999999999999999", 8, 8},
		{"among other parameters", "offset=3&limit=5", 8, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/?"+tt.query, http.NoBody)
			assert.Equal(t, tt.want, QueryInt(req, "limit", tt.def))
		})
	}
}

func TestNoStore(t *testing.T) {
	// The middleware is set before the next writes: the two headers ride a 200, a 404 the
	// next writes itself and an error body, and a next that sets its own Cache-Control
	// keeps its value — the middleware never overrides what follows it.
	next := func(status int, ownCache string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if ownCache != "" {
				w.Header().Set("Cache-Control", ownCache)
			}
			switch status {
			case http.StatusOK:
				WriteJSON(w, http.StatusOK, map[string]string{"ok": "yes"})
			case http.StatusNotFound:
				http.Error(w, "not found", http.StatusNotFound)
			default:
				WriteError(w, status, "boom")
			}
		})
	}
	tests := []struct {
		name     string
		status   int
		ownCache string
	}{
		{"200", http.StatusOK, ""},
		{"404 written by the next", http.StatusNotFound, ""},
		{"error body", http.StatusInternalServerError, ""},
		{"the next's own Cache-Control stands", http.StatusOK, "no-cache"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			NoStore(next(tt.status, tt.ownCache)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", http.NoBody))
			assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
			want := "no-store"
			if tt.ownCache != "" {
				want = tt.ownCache
			}
			assert.Equal(t, want, rec.Header().Get("Cache-Control"))
		})
	}
}
