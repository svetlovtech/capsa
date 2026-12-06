package capsa

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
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
	h <- r.Message
	return nil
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
	srv := NewServer(&Config{HelixURL: "http://127.0.0.1:6969", IndexInterval: 40 * time.Millisecond}, nil)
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
	srv := NewServer(&Config{HelixURL: "http://127.0.0.1:6969", IndexInterval: 40 * time.Millisecond}, nil)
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
	srv := NewServer(&Config{HelixURL: "http://127.0.0.1:6969", IndexInterval: 40 * time.Millisecond}, embed.NewFake(store.VectorDim))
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
	srv := NewServer(&Config{HelixURL: "http://127.0.0.1:6969", IndexInterval: time.Hour}, nil)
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
