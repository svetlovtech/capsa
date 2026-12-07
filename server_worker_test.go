package capsa

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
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

// logSignal is a slog handler that hands every record to the test: a sync
// point on what the worker did, instead of a sleep.
type logSignal chan string

func (h logSignal) Enabled(context.Context, slog.Level) bool { return true }

func (h logSignal) Handle(_ context.Context, r slog.Record) error { //nolint:gocritic // the slog.Handler signature
	h <- r.Message + attrsOf(&r)
	return nil
}

// attrsOf is a record's attributes after its message, ` key=value` each:
// what a pass reports — a count, an error's text — never a query.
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

// The worker runs the lease janitor with no embeddings provider configured
// — at start, so a restart frees what ran out while the server was down, and
// then at every interval, so a worker that goes silent loses its task.
func TestWorkerRunsTheJanitorWithoutAProvider(t *testing.T) {
	client := testdb.New(t)
	srv := NewServer(&Config{HelixURL: urlLocalHelix, IndexInterval: 40 * time.Millisecond}, nil)
	logs := logSignal(make(chan string, 16))
	require.NoError(t, srv.Start(context.Background(), client, slog.New(logs)))
	assert.False(t, srv.svc.HasEmbeddings(), "word-search only: the worker used to return at once here")
	_, tok, err := srv.svc.CreateToken(t.Context(), "test", "worker", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	// A claim stores `lease_until` as epoch millis; the test moves it into
	// the past with the engine's own clock — the server's clock decides a
	// lease's end, so the fixture borrows it — a number, as a claim writes.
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

// The worker runs the session janitor beside the lease one, with no provider
// (P3e): a session whose end passed is removed at start, without waiting an
// interval, and one that runs out while the server is up at the next pass. A
// live one stands.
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
	// A session that ended before it was made, behind the service: the
	// server's clock has it ran out — no sleep.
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

// With a provider the worker's pass gives the waiting episodes their backlog
// vectors, before the pending chunks: an episode remembered while nobody
// read the inbox is clustered by the first read after the next tick. The log
// line says how many, never a note.
func TestWorkerEmbedsWaitingEpisodes(t *testing.T) {
	client := testdb.New(t)
	srv := NewServer(&Config{HelixURL: urlLocalHelix, IndexInterval: 40 * time.Millisecond}, embed.NewFake(store.VectorDim))
	logs := logSignal(make(chan string, 64))
	require.NoError(t, srv.Start(context.Background(), client, slog.New(logs)))
	_, tok, err := srv.svc.CreateToken(t.Context(), "test", "worker", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	const note = "ЗаметкаCANARY-5177c2-worker: the worker must never log a note"
	id, err := srv.svc.Remember(t.Context(), tok, "kb", note)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.RunWorker(ctx) }()
	logs.waitLog(t, "capsa: embedded waiting episodes")
	cancel()
	<-done
	for {
		select { // drain: nothing logged may carry the note
		case msg := <-logs:
			assert.NotContains(t, msg, note)
		default:
			goto drained
		}
	}
drained:
	// The backlog vector is the store's to read: the queue carries it once
	// the pass gave it one (nil until then).
	repo := store.New(client)
	b, err := repo.GetBundle(t.Context(), "kb")
	require.NoError(t, err)
	queue, err := repo.ListEpisodeQueue(t.Context(), b.ID, 0, 10)
	require.NoError(t, err)
	require.Len(t, queue, 1)
	assert.Equal(t, id, queue[0].ID, "the episode of the note that was remembered")
	require.NotNil(t, queue[0].Vector, "the pass gave the episode its backlog vector")
	page, err := srv.svc.Inbox(t.Context(), tok, "kb", 0, 0)
	require.NoError(t, err)
	assert.Equal(t, "vector", page.Mode)
	assert.Equal(t, 1, page.Remaining)
}

// With no user the start says once how the first is made — no route makes a
// user — and says nothing once one exists. The line names a command, never a
// secret.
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

	// A user made behind the service (no hash is computed here): the same
	// call at the start is silent — the handler is called in line, so the
	// channel is read the moment the call returns.
	_, err := store.New(client).CreateUser(t.Context(), "alice", "not-a-hash", nil)
	require.NoError(t, err)
	srv.noteNoUser(t.Context())
	assert.Empty(t, logs, "a user exists: nothing is said")
}

// seedQueryLog puts n rows of the query log straight onto the graph, a
// millisecond apart and stamped `ago` back — one statement a batch, for a
// fixture of a thousand and more. The fold and the prune cut by `at` on the
// clock of now, so the fixture gives the stamps, as the lease one does, from
// one base: a millisecond is never shared, which the fold's page cut reads.
// A fixture, not a write: no nid, and a text of its own.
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

// queryLogShape is what the test reads of the query log: how many rows, and
// the oldest and the youngest of them, as ages on the engine's clock.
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

// The worker keeps the query log: each pass folds a page of it into the
// statistics' counters, and the retention deletes the folded rows older than
// CAPSA_QUERYLOG_RETENTION_DAYS — on the first pass, then once an hour. The
// stamps are the fixture's, on the engine's clock; the passes read the clock
// of now. The lines say counts, never a query.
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
			// A full page folds a thousand less one — the millisecond the row
			// after it may share stays whole — and the prune takes what it
			// folded: two stay, the next pass folds them, and no prune runs
			// again that hour.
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
