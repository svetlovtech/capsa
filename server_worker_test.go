package capsa

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// logSignal is a slog handler that hands every record to the test: a sync point instead of a sleep.
type logSignal chan string

func (h logSignal) Enabled(context.Context, slog.Level) bool { return true }

func (h logSignal) Handle(_ context.Context, r slog.Record) error { //nolint:gocritic // the slog.Handler signature
	h <- r.Message + attrsOf(&r)
	return nil
}

// attrsOf is a record's attributes, ` key=value` each: what a pass reports, never a query.
func attrsOf(r *slog.Record) string {
	var b strings.Builder
	r.Attrs(func(a slog.Attr) bool {
		fmt.Fprintf(&b, " %s=%v", a.Key, a.Value)
		return true
	})
	return b.String()
}

func (h logSignal) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h logSignal) WithGroup(string) slog.Handler      { return h }

// waitLog waits for a log message that contains s, skipping the others.
func (h logSignal) waitLog(t *testing.T, s string) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case msg := <-h:
			if strings.Contains(msg, s) {
				return
			}
		case <-deadline:
			t.Fatalf("no log line %q from the worker", s)
		}
	}
}

// The worker runs the lease janitor with no provider: at start, and then at every interval.
func TestWorkerRunsTheJanitorWithoutAProvider(t *testing.T) {
	client := testdb.New(t)
	srv := NewServer(&Config{HelixURL: urlLocalHelix, IndexInterval: 40 * time.Millisecond}, nil)
	logs := logSignal(make(chan string, 16))
	require.NoError(t, srv.Start(context.Background(), client, slog.New(logs)))
	assert.False(t, srv.svc.HasEmbeddings(), "word-search only: the worker used to return at once here")
	_, tok, err := srv.svc.CreateToken(t.Context(), "test", "worker", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	// A claim stores `lease_until` as epoch millis; the fixture moves it into the past with the engine's own clock.
	expire := func(conceptPath string) {
		_, err := client.Cypher(t.Context(), "test_expire_lease",
			"MATCH (c:Concept {key: $key}) SET c.lease_until = timestamp() - 3600000",
			map[string]any{"key": "kb/" + conceptPath})
		require.NoError(t, err)
	}

	// A task left in_progress by a worker that died while the server was down.
	stuck, err := srv.svc.TaskCreate(t.Context(), tok, "kb", service.TaskInput{Title: "stuck"})
	require.NoError(t, err)
	_, err = srv.svc.ClaimTask(t.Context(), tok, "kb", stuck.Path, "w")
	require.NoError(t, err)
	expire(stuck.Path)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.RunWorker(ctx) }()
	logs.waitLog(t, "tasks released whose lease ran out")
	got, err := srv.svc.GetConcept(t.Context(), tok, "kb", stuck.Path)
	require.NoError(t, err)
	assert.Equal(t, okf.TaskOpen, got.Status, "released at start, without waiting an interval")

	// One that runs out while the server is up: the next pass takes it.
	later, err := srv.svc.TaskCreate(t.Context(), tok, "kb", service.TaskInput{Title: "later"})
	require.NoError(t, err)
	_, err = srv.svc.ClaimTask(t.Context(), tok, "kb", later.Path, "w")
	require.NoError(t, err)
	expire(later.Path)
	logs.waitLog(t, "tasks released whose lease ran out")
	got, err = srv.svc.GetConcept(t.Context(), tok, "kb", later.Path)
	require.NoError(t, err)
	assert.Equal(t, okf.TaskOpen, got.Status)

	cancel()
	<-done
}

// The session janitor runs beside the lease one: a session that ran out is removed at start or at the next pass; a live one stands.
func TestWorkerExpiresSessions(t *testing.T) {
	client := testdb.New(t)
	srv := NewServer(&Config{HelixURL: urlLocalHelix, IndexInterval: 40 * time.Millisecond}, nil)
	logs := logSignal(make(chan string, 16))
	require.NoError(t, srv.Start(context.Background(), client, slog.New(logs)))
	repo := store.New(client)
	const password = "a password long enough"
	u, err := srv.svc.AddUser(t.Context(), "cli:user", "alice", password)
	require.NoError(t, err)
	live, _, err := srv.svc.Login(t.Context(), "alice", password, "127.0.0.1")
	require.NoError(t, err)
	// A session that ended before it was made, behind the service: the server's clock has it ran out.
	sum := sha256.Sum256([]byte("ran-out"))
	dead := hex.EncodeToString(sum[:])
	_, err = repo.CreateSession(t.Context(), u.ID, dead, -time.Second, nil)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.RunWorker(ctx) }()
	const line = "sessions removed whose end passed"
	logs.waitLog(t, line)
	n, err := srv.svc.ExpireSessions(t.Context())
	require.NoError(t, err)
	assert.Zero(t, n, "the worker's pass took it at start")

	// One that runs out while the server is up: the next pass takes it.
	_, err = repo.CreateSession(t.Context(), u.ID, dead, -time.Second, nil)
	require.NoError(t, err)
	logs.waitLog(t, line)
	n, err = srv.svc.ExpireSessions(t.Context())
	require.NoError(t, err)
	assert.Zero(t, n, "the next pass took it")

	cancel()
	<-done
	// The live one stands.
	tok, err := srv.svc.SessionToken(t.Context(), live)
	require.NoError(t, err)
	assert.Equal(t, []string{store.ScopeAdmin}, tok.Scopes)
}

// With no user the start says once how the first is made; the line names a command, never a secret.
func TestWorkerSaysWhenNobodyCanSignIn(t *testing.T) {
	client := testdb.New(t)
	srv := NewServer(&Config{HelixURL: urlLocalHelix, IndexInterval: time.Hour}, nil)
	logs := logSignal(make(chan string, 16))
	require.NoError(t, srv.Start(context.Background(), client, slog.New(logs)))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.RunWorker(ctx) }()
	logs.waitLog(t, "no user can sign in to the console")
	cancel()
	<-done

	// A user made behind the service: the same call at the start is silent.
	_, err := store.New(client).CreateUser(t.Context(), "alice", "not-a-hash", nil)
	require.NoError(t, err)
	srv.noteNoUser(t.Context())
	assert.Empty(t, logs, "a user exists: nothing is said")
}

// seedQueryLog puts n rows of the query log straight onto the graph, a
// millisecond apart, one statement a batch. The stamps are the fixture's: a
// millisecond is never shared, which the fold's page cut reads.
func seedQueryLog(t *testing.T, client *helixdb.Client, n int, ago time.Duration) {
	t.Helper()
	base := time.Now().Add(-ago).UnixMilli()
	for lo := range n {
		if lo%500 != 0 {
			continue
		}
		rows := make([]map[string]any, 0, min(500, n-lo))
		for i := lo; i < min(lo+500, n); i++ {
			rows = append(rows, map[string]any{"i": i})
		}
		_, err := client.Cypher(t.Context(), "seed_query_log",
			"UNWIND $rows AS r CREATE (:QueryLog {tool: $tool, mode: $mode, query: $query, latency_ms: 1, results: 0, at: $base - r.i})",
			map[string]any{"rows": rows, "base": base, "tool": "memory_search", "mode": "fts", "query": "fixture"})
		require.NoError(t, err)
	}
}

// queryLogShape: how many rows, and the oldest and the youngest, as ages on the engine's clock.
type queryLogShape struct {
	rows             int
	oldest, youngest time.Duration
}

// shapeOfQueryLog reads the log's shape in one statement.
func shapeOfQueryLog(t *testing.T, client *helixdb.Client) queryLogShape {
	t.Helper()
	res, err := client.Cypher(t.Context(), "query_log_ages", "MATCH (n:QueryLog) RETURN n.at AS at, timestamp() AS now", nil)
	require.NoError(t, err)
	shape := queryLogShape{rows: len(res.Rows)}
	for i, row := range res.Rows {
		age := time.Duration(queryLogNumber(t, row[1])-queryLogNumber(t, row[0])) * time.Millisecond
		if i == 0 || age > shape.oldest {
			shape.oldest = age
		}
		if i == 0 || age < shape.youngest {
			shape.youngest = age
		}
	}
	return shape
}

// queryLogNumber reads a number the engine answered.
func queryLogNumber(t *testing.T, v any) int64 {
	t.Helper()
	n, ok := v.(json.Number)
	require.True(t, ok, "a number came back as %T", v)
	i, err := n.Int64()
	require.NoError(t, err)
	return i
}

// The worker keeps the query log: each pass folds a page of it, and the
// retention deletes the folded rows older than CAPSA_QUERYLOG_RETENTION_DAYS. The lines say counts, never a query.
func TestWorkerFoldsAndPrunesTheQueryLog(t *testing.T) {
	const (
		day       = 24 * time.Hour
		tolerance = time.Minute
		folded    = "capsa: query log rows folded count="
		pruned    = "capsa: query log rows pruned count="
	)
	type seed struct {
		n   int
		ago time.Duration
	}
	for _, tt := range []struct {
		name      string
		retention int
		seeded    []seed
		lines     []string // the worker's lines, in order, each as it is
		want      queryLogShape
		noPrune   bool
	}{
		{
			name:      "30 days: a folded row 31 days old is deleted, one 29 days old and one younger than the grace stay",
			retention: 30,
			seeded:    []seed{{3, 31 * day}, {3, 29 * day}, {1, 0}},
			lines:     []string{folded + "6", pruned + "3"},
			want:      queryLogShape{rows: 4, oldest: 29 * day, youngest: 0},
		},
		{
			name:      "0 keeps every row: the fold runs and the prune is off",
			retention: 0,
			seeded:    []seed{{3, 31 * day}, {3, 29 * day}, {1, 0}},
			lines:     []string{folded + "6"},
			want:      queryLogShape{rows: 7, oldest: 31 * day, youngest: 0},
			noPrune:   true,
		},
		{
			name:      "a page a pass: a row the page left is never deleted before a fold counts it",
			retention: 30,
			seeded:    []seed{{1001, 31 * day}},
			// A full page folds a thousand less one, and the prune takes what it folded:
			// two stay, the next pass folds them, and no prune runs again that hour.
			lines: []string{"capsa: query log rows pruned", "capsa: query log rows folded"},
			want:  queryLogShape{rows: 1_001 - (store.QueryLogFoldPage - 1), oldest: 31 * day, youngest: 31 * day},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testdb.New(t)
			srv := NewServer(&Config{HelixURL: urlLocalHelix, IndexInterval: 40 * time.Millisecond, QueryLogRetentionDays: tt.retention}, nil)
			logs := logSignal(make(chan string, 64))
			require.NoError(t, srv.Start(context.Background(), client, slog.New(logs)))
			for _, s := range tt.seeded {
				seedQueryLog(t, client, s.n, s.ago)
			}

			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { defer close(done); _ = srv.RunWorker(ctx) }()
			for _, line := range tt.lines {
				logs.waitLog(t, line)
			}
			cancel()
			<-done
			for {
				select { // drain: no line pruned where nothing is to prune, none carries a query
				case msg := <-logs:
					if tt.noPrune {
						assert.NotContains(t, msg, "query log rows pruned", msg)
					}
					assert.NotContains(t, msg, "fixture", "no log line carries a query")
				default:
					goto drained
				}
			}
		drained:
			got := shapeOfQueryLog(t, client)
			assert.Equal(t, tt.want.rows, got.rows, "rows left")
			assert.WithinDuration(t, time.Time{}.Add(tt.want.oldest), time.Time{}.Add(got.oldest), tolerance, "the oldest row's age")
			assert.WithinDuration(t, time.Time{}.Add(tt.want.youngest), time.Time{}.Add(got.youngest), tolerance, "the youngest row's age")
		})
	}
}

// The worker finishes an import that came over /api/v1 as it finishes any write: one pass of
// indexOnce gives the pending chunks their vectors and, in the same tick, its nearOnce makes the
// near edges. The route does neither.
func TestWorkerFinishesAnImportOverTheAPI(t *testing.T) {
	client := testdb.New(t)
	srv := NewServer(&Config{HelixURL: urlLocalHelix}, embed.NewFake(store.VectorDim))
	logger, logs := logging()
	require.NoError(t, srv.Start(t.Context(), client, logger))
	admin, _, err := srv.svc.CreateToken(t.Context(), "test", "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	full, tok, err := srv.svc.CreateToken(t.Context(), "test", "agent", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	post := func(path, plaintext, contentType string, r io.Reader) int {
		req := httptest.NewRequest(http.MethodPost, path, r)
		req.Header.Set("Authorization", "Bearer "+plaintext)
		req.Header.Set("Content-Type", contentType)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	require.Equal(t, http.StatusCreated, post("/api/admin/bundles", admin, "application/json", strings.NewReader(`{"slug":"kb"}`)))

	// A form, as a script sends it: a file's part to a file of the bundle.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, p := range []string{"a", "b", "c"} {
		w, err := mw.CreateFormFile(p+".md", "file.md")
		require.NoError(t, err)
		_, err = io.WriteString(w, "---\ntype: Note\n---\n# "+p+"\n\n"+p+" the note.\n")
		require.NoError(t, err)
	}
	require.NoError(t, mw.Close())
	require.Equal(t, http.StatusOK, post("/api/v1/bundles/kb/import", full, mw.FormDataContentType(), &body))
	waiting, err := srv.svc.NearWaiting(t.Context())
	require.NoError(t, err)
	assert.EqualValues(t, 3, waiting, "the route makes no edge: the concepts wait for the worker")

	logs.Reset()
	srv.indexOnce(t.Context())
	waiting, err = srv.svc.NearWaiting(t.Context())
	require.NoError(t, err)
	assert.Zero(t, waiting, "indexOnce, and its nearOnce in the same tick, finished the import")
	assert.Contains(t, logs.String(), "capsa: near edges made")
	assert.Contains(t, logs.String(), "concepts=3", "the three concepts of the import")
	v, err := srv.svc.GetConcept(t.Context(), tok, "kb", "a")
	require.NoError(t, err)
	edges, pending, err := srv.svc.NearEdges(t.Context(), v)
	require.NoError(t, err)
	assert.False(t, pending)
	assert.Len(t, edges, 2, "the two other concepts of the bundle")
}
