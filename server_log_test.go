package capsa

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The server's logger is the one its gates log through — the bearer's on /mcp, a session's on the admin API —
// as the process configures it: under a handler at error the lines are not written, under a JSON handler each is
// one JSON object at warn. Never to slog's default, which the process never sets.
func TestTheGatesOfTheServerLogToItsLogger(t *testing.T) {
	const (
		tokens   = "capsa: token store unavailable"
		sessions = "capsa: session store unavailable"
	)
	for _, lc := range []struct {
		name   string
		level  slog.Level
		writes bool
	}{
		{"under a handler at error", slog.LevelError, false},
		{"under a JSON handler", slog.LevelInfo, true},
	} {
		t.Run(lc.name, func(t *testing.T) {
			var logs, dflt bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: lc.level}))
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&dflt, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })

			// The store dies under the server: every question of it fails from here on.
			st, db, _ := teststore.StoreOnDB(t)
			srv := NewServer(&Config{DatabaseURL: urlLocalDatabase}, nil)
			require.NoError(t, srv.Start(t.Context(), st, logger))
			require.NoError(t, db.Close())
			ask := func(method, path string, headers map[string]string) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(method, path, http.NoBody)
				req.RemoteAddr, req.Host = "127.0.0.1:4000", "127.0.0.1:8116"
				for name, value := range headers {
					req.Header.Set(name, value)
				}
				srv.Handler().ServeHTTP(rec, req)
				return rec
			}
			rec := ask(http.MethodPost, "/mcp", map[string]string{"Authorization": "Bearer mem_never-minted000000000000000000"})
			assert.Equal(t, http.StatusServiceUnavailable, rec.Code, "the bearer's store, on /mcp: %s", rec.Body.String())
			rec = ask(http.MethodGet, "/api/admin/bundles", map[string]string{
				"Cookie": bearer.SessionCookie + "=a-session-token-nobody-issued-000000", "Sec-Fetch-Site": "same-origin"})
			assert.Equal(t, http.StatusServiceUnavailable, rec.Code, "the session's store, on the admin API: %s", rec.Body.String())

			assert.Empty(t, dflt.String(), "slog's default, which the process never sets, is told nothing")
			levels := map[string]any{} // a line's message: its level
			for raw := range strings.SplitSeq(strings.TrimSpace(logs.String()), "\n") {
				if raw == "" {
					continue
				}
				var line map[string]any
				require.NoError(t, json.Unmarshal([]byte(raw), &line), "a JSON line: %s", raw)
				levels[fmt.Sprint(line["msg"])] = line["level"]
			}
			for _, msg := range []string{tokens, sessions} {
				level, written := levels[msg]
				if !lc.writes {
					assert.False(t, written, "%q is not written under a handler at error: %s", msg, logs.String())
					continue
				}
				assert.Equal(t, "WARN", level, msg)
			}
			if !lc.writes {
				assert.Empty(t, logs.String(), "nothing reaches the server's logger at error")
			}
		})
	}
}
