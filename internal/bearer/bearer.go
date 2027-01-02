// Package bearer authenticates HTTP requests with the service's bearer tokens. The MCP endpoint and the admin
// API both go through it, so a scope cannot be forgotten in one of the transports.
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

const tokenKey ctxKey = 0

type ctxKey int

// authenticator is the gate's need of the agent tokens: Authenticate turns a bearer's text into its token. The gates
// take it rather than the service, so what a door asks of the tokens is written here once. It is unexported: every door
// passes the value the service's Tokens() answers, which satisfies it, and none names the type.
type authenticator interface {
	Authenticate(ctx context.Context, plaintext string) (*store.Token, error)
}

// sessions is the gate's need of the console's login: SessionOn reads a session's cookie on the route's base. As
// authenticator it is unexported, and a door passes the value the service's Console() answers.
type sessions interface {
	SessionOn(ctx context.Context, token, slug string) (*store.Token, *store.Session, error)
}

// Wrap requires a valid bearer token on every request and, when scope is not empty, that the token carries it.
// A token store that fails answers 503, not "invalid token": the latter made agents re-issue perfectly good tokens.
// The gate's line — a store that fails — goes to logger; none given, to slog's default.
func Wrap(tokens authenticator, scope string, next http.Handler, logger *slog.Logger) http.Handler {
	logger = logOf(logger)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok, ok := authenticate(tokens, logger, w, r)
		if !ok {
			return
		}
		serve(w, r, tok, scope, next)
	})
}

// logOf is the logger a gate was given: none, and its lines go to slog's default.
func logOf(logger *slog.Logger) *slog.Logger {
	if logger == nil {
		return slog.Default()
	}
	return logger
}

// authenticate reads the bearer token of r. False is a refusal already written: 401 without a bearer header,
// 403 for a token that is unknown or inactive, 503 for a store that fails — one line at warn, to logger.
func authenticate(tokens authenticator, logger *slog.Logger, w http.ResponseWriter, r *http.Request) (*store.Token, bool) {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		writeError(w, http.StatusUnauthorized, "Missing or invalid Authorization header")
		return nil, false
	}
	tok, err := tokens.Authenticate(r.Context(), strings.TrimSpace(auth[len("Bearer "):]))
	switch {
	case err == nil:
	case errors.Is(err, service.ErrNotFound), errors.Is(err, service.ErrForbidden):
		writeError(w, http.StatusForbidden, "Invalid or inactive bearer token")
		return nil, false
	default:
		logger.Warn("capsa: token store unavailable", "error", err)
		writeError(w, http.StatusServiceUnavailable, "Token storage is unavailable, try again later")
		return nil, false
	}
	return tok, true
}

// serve is the scope check of Wrap and of the session's gate; the token goes into the request's context, as From reads it.
func serve(w http.ResponseWriter, r *http.Request, tok *store.Token, scope string, next http.Handler) {
	if scope != "" && !tok.HasScope(scope) {
		writeError(w, http.StatusForbidden, fmt.Sprintf("this token (%s) has no %q scope", tok.Name, scope))
		return
	}
	next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), tokenKey, tok)))
}

// From returns the token the request was authenticated with, nil when none.
func From(ctx context.Context) *store.Token {
	tok, _ := ctx.Value(tokenKey).(*store.Token)
	return tok
}

const sessionKey ctxKey = 1

// SessionOf returns the session a request's cookie was admitted by — its grants as they stand at the request,
// each with the base's slug and the level on it. Nil when the request came with a bearer token, or with none:
// a token holds no level.
func SessionOf(ctx context.Context) *store.Session {
	sess, _ := ctx.Value(sessionKey).(*store.Session)
	return sess
}

func writeError(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"detail": detail})
}
