package bearer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// failedStore is a store that failed, as the gates' two needs see it: one error to whatever is asked — as a
// closed pool answers. A fake, since what the server answers to its store failing is the server tests' question.
type failedStore struct{ err error }

func (s failedStore) Authenticate(context.Context, string) (*store.Token, error) { return nil, s.err }

func (s failedStore) SessionOn(context.Context, string, string) (*store.Token, *store.Session, error) {
	return nil, nil, s.err
}

// The gates' lines — a token store that fails, a session store that fails — go to the logger the gate was
// given, as the process configures it: under a handler at error nothing is written, under a JSON handler the
// line is one JSON object at warn. Never to slog's default, which the process never sets. No server: the stores
// are fakes, and the token is any text — nothing reads it past the store that failed.
func TestTheGatesLogToTheLoggerGiven(t *testing.T) {
	const anyToken = "any text"
	down := failedStore{err: errors.New("the store is closed")}
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("an unavailable store admits nothing") })

	tests := []struct {
		name  string
		line  string // the line the site writes
		drive func(t *testing.T, logger *slog.Logger)
	}{
		{"the bearer's store, on /mcp and /api/v1", "capsa: token store unavailable", func(t *testing.T, logger *slog.Logger) {
			t.Helper()
			rec := call(t, Wrap(down, store.ScopeWrite, next, logger), "Bearer "+anyToken)
			assertRefusal(t, rec, http.StatusServiceUnavailable, "Token storage is unavailable, try again later")
		}},
		{"the session's store, on the admin API", "capsa: session store unavailable", func(t *testing.T, logger *slog.Logger) {
			t.Helper()
			rec := send(t, WrapAdminAs(down, down, store.ScopeAdmin, store.ScopeWrite, next, logger), hostConsole, peerBrowser, theCookie(anyToken))
			assertRefusal(t, rec, http.StatusServiceUnavailable, "Session storage is unavailable, try again later")
		}},
	}
	for _, tt := range tests {
		for _, lc := range []struct {
			name   string
			level  slog.Level
			writes bool
		}{
			{"under a handler at error", slog.LevelError, false},
			{"under a JSON handler", slog.LevelInfo, true},
		} {
			t.Run(tt.name+" "+lc.name, func(t *testing.T) {
				var lines, dflt bytes.Buffer
				logger := slog.New(slog.NewJSONHandler(&lines, &slog.HandlerOptions{Level: lc.level}))
				previous := slog.Default()
				slog.SetDefault(slog.New(slog.NewJSONHandler(&dflt, nil)))
				t.Cleanup(func() { slog.SetDefault(previous) })

				tt.drive(t, logger)

				assert.Empty(t, dflt.String(), "slog's default, which the process never sets, is told nothing")
				if !lc.writes {
					assert.Empty(t, lines.String(), "nothing is written under a handler at error")
					return
				}
				var line map[string]any
				require.NoError(t, json.Unmarshal(lines.Bytes(), &line), "one JSON line: %s", lines.String())
				assert.Equal(t, "WARN", line["level"])
				assert.Equal(t, tt.line, line["msg"])
			})
		}
	}
}
