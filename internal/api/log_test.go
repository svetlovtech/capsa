package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The handler's own lines — a session that cannot be ended or read, an export cut — go to the logger LoggingTo
// named, as the process configures it: under a handler at error nothing is written, under a JSON handler the
// line is one JSON object at warn. Never to slog's default, which the process never sets.
func TestTheHandlerLogsToTheLoggerGiven(t *testing.T) {
	type stood struct {
		mux      *http.ServeMux
		watched  *secretStore
		issued   string // a live session's cookie
		exporter string // a token that reads
	}
	// stand mounts the handler over a live store whose one question fails when armed, with a session and a
	// bundle to export.
	stand := func(t *testing.T, logger *slog.Logger) stood {
		t.Helper()
		watched := &secretStore{Store: teststore.Store(t)}
		live := service.New(watched, nil, slog.New(slog.DiscardHandler), service.Config{})
		storesOf[live] = watched
		add(t, live, userAlice)
		issued, _, err := live.Console().Login(t.Context(), userAlice, alicePassword, "127.0.0.1")
		require.NoError(t, err)
		admin, _, err := live.Tokens().CreateToken(t.Context(), nameTest, "log-admin", []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}, nil)
		require.NoError(t, err)
		exporter, _, err := live.Tokens().CreateToken(t.Context(), nameTest, "log-exporter", []string{store.ScopeRead}, nil)
		require.NoError(t, err)
		h := NewHandler(live).LoggingTo(logger)
		mux := http.NewServeMux()
		h.Register(mux)
		made := call(t, mux, http.MethodPost, "/api/admin/bundles", admin, `{"slug":"ops","title":"Ops"}`)
		require.Equal(t, http.StatusCreated, made.status, made.raw)
		return stood{mux: mux, watched: watched, issued: issued, exporter: exporter}
	}

	tests := []struct {
		name  string
		line  string // the line the site writes
		drive func(t *testing.T, s stood)
	}{
		{"a logout whose delete fails", "capsa: ending a session", func(t *testing.T, s stood) {
			t.Helper()
			s.watched.failLogout.Store(true)
			rec := write(s.mux, carrying(from(t, http.MethodPost, "/api/admin/logout", ""), s.issued))
			assert.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
		}},
		{"a /me whose read of the user fails", "capsa: reading a session", func(t *testing.T, s stood) {
			t.Helper()
			s.watched.failUser.Store(true)
			rec := write(s.mux, carrying(from(t, http.MethodGet, "/api/admin/me", ""), s.issued))
			assert.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
		}},
		{"an export cut over HTTP", "capsa: an export over HTTP was cut", func(t *testing.T, s stood) {
			t.Helper()
			req := httptest.NewRequest(http.MethodGet, "/api/v1/bundles/ops/export", http.NoBody)
			req.Header.Set("Authorization", "Bearer "+s.exporter)
			panicked := func() (recovered any) {
				defer func() { recovered = recover() }()
				s.mux.ServeHTTP(&cutResponse{header: http.Header{}}, req)
				return nil
			}()
			require.Equal(t, http.ErrAbortHandler, panicked, "the panic that cuts the answer goes on to the server")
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

				tt.drive(t, stand(t, logger))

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
