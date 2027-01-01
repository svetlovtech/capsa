package bearer

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The gates' lines — a token store that fails, a session store that fails — go to the logger the gate was
// given, as the process configures it: under a handler at error nothing is written, under a JSON handler the
// line is one JSON object at warn. Never to slog's default, which the process never sets.
func TestTheGatesLogToTheLoggerGiven(t *testing.T) {
	svc := newService(t)
	token := openSession(t, svc, "alice")
	// The store of a database that is closed: every question of it fails.
	st, db, _ := teststore.StoreOnDB(t)
	require.NoError(t, db.Close())
	dead := service.New(st, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("an unavailable store admits nothing") })

	tests := []struct {
		name  string
		line  string // the line the site writes
		drive func(t *testing.T, logger *slog.Logger)
	}{
		{"the bearer's store, on /mcp and /api/v1", "capsa: token store unavailable", func(t *testing.T, logger *slog.Logger) {
			t.Helper()
			rec := call(t, Wrap(dead.Tokens(), store.ScopeWrite, next, logger), "Bearer "+token)
			assertRefusal(t, rec, http.StatusServiceUnavailable, "Token storage is unavailable, try again later")
		}},
		{"the session's store, on the admin API", "capsa: session store unavailable", func(t *testing.T, logger *slog.Logger) {
			t.Helper()
			rec := send(t, WrapAdminAs(dead.Tokens(), dead.Console(), store.ScopeAdmin, store.ScopeWrite, next, logger), hostConsole, peerBrowser, theCookie(token))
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
