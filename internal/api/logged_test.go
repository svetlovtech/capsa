package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// loggedAPI mounts the admin routes over an empty database, with no embeddings
// provider, and keeps the service's log lines, so that a test can pin what
// never reaches them.
func loggedAPI(t *testing.T) (*service.Service, http.Handler, string, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	svc := service.New(teststore.Store(t), nil, slog.New(slog.NewTextHandler(logs, nil)), service.Config{})
	h := NewHandler(svc)
	mux := http.NewServeMux()
	h.Register(mux)
	plaintext, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	return svc, mux, plaintext, logs
}
