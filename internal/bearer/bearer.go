// Package bearer authenticates HTTP requests with the service's bearer
// tokens. The MCP endpoint and the admin API both go through it: one gate, so
// that a scope cannot be forgotten in one of the transports.
package bearer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// tokenKey is the context key of the authenticated token.
const tokenKey ctxKey = 0

type ctxKey int

// Wrap requires a valid bearer token on every request and, when scope is not
// empty, that the token carries it. A token store that fails answers 503, not
// "invalid token": the latter made agents re-issue perfectly good tokens.
func Wrap(svc *service.Service, scope string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			writeError(w, http.StatusUnauthorized, "Missing or invalid Authorization header")
			return
		}
		tok, err := svc.Authenticate(r.Context(), strings.TrimSpace(auth[len("Bearer "):]))
		switch {
		case err == nil:
		case errors.Is(err, store.ErrNotFound), errors.Is(err, service.ErrForbidden):
			writeError(w, http.StatusForbidden, "Invalid or inactive bearer token")
			return
		default:
			slog.Warn("capsa: token store unavailable", "error", err)
			writeError(w, http.StatusServiceUnavailable, "Token storage is unavailable, try again later")
			return
		}
		serve(w, r, tok, scope, next)
	})
}

// serve lets an authenticated token through when it carries the scope: the
// token is in the request's context, as From reads it. The scope check of
// Wrap and of the session's gate is this one.
func serve(w http.ResponseWriter, r *http.Request, tok *store.Token, scope string, next http.Handler) {
	if scope != "" && !tok.HasScope(scope) {
		writeError(w, http.StatusForbidden, fmt.Sprintf("this token (%s) has no %q scope", tok.Name, scope))
		return
	}
	next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), tokenKey, tok)))
}

// WithToken returns ctx carrying tok, as Wrap does once it has
// authenticated a request: for tests that call handlers directly.
func WithToken(ctx context.Context, tok *store.Token) context.Context {
	return context.WithValue(ctx, tokenKey, tok)
}

// From returns the token the request was authenticated with, nil when none.
func From(ctx context.Context) *store.Token {
	tok, _ := ctx.Value(tokenKey).(*store.Token)
	return tok
}

func writeError(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"detail": detail})
}
