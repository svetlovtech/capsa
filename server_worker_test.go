package capsa

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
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
	st, db, _ := teststore.StoreOnDB(t)
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, IndexInterval: 40 * time.Millisecond}, nil)
	logs := logSignal(make(chan string, 16))
	require.NoError(t, srv.Start(context.Background(), st, slog.New(logs)))
	assert.False(t, srv.svc.HasEmbeddings(), "word-search only: the worker used to return at once here")
	_, tok, err := srv.svc.Tokens().CreateToken(t.Context(), "test", "worker", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	// A claim stores `lease_until`; the fixture moves it into the past with the server's own clock.
	expire := func(conceptPath string) {
		_, err := db.ExecContext(t.Context(), `UPDATE concepts SET lease_until = now() - interval '1 hour' WHERE key = $1`,
			"kb/"+conceptPath)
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
	st := teststore.Store(t)
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, IndexInterval: 40 * time.Millisecond}, nil)
	logs := logSignal(make(chan string, 16))
	require.NoError(t, srv.Start(context.Background(), st, slog.New(logs)))
	const password = "a password long enough"
	u, err := srv.svc.Console().AddUser(t.Context(), "cli:user", "alice", password)
	require.NoError(t, err)
	live, _, err := srv.svc.Console().Login(t.Context(), "alice", password, "127.0.0.1")
	require.NoError(t, err)
	// A session that ended before it was made, behind the service: the server's clock has it ran out.
	sum := sha256.Sum256([]byte("ran-out"))
	dead := hex.EncodeToString(sum[:])
	_, err = st.CreateSession(t.Context(), u.ID, dead, -time.Second, nil)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.RunWorker(ctx) }()
	const line = "sessions removed whose end passed"
	logs.waitLog(t, line)
	n, err := srv.svc.Console().ExpireSessions(t.Context())
	require.NoError(t, err)
	assert.Zero(t, n, "the worker's pass took it at start")

	// One that runs out while the server is up: the next pass takes it.
	_, err = st.CreateSession(t.Context(), u.ID, dead, -time.Second, nil)
	require.NoError(t, err)
	logs.waitLog(t, line)
	n, err = srv.svc.Console().ExpireSessions(t.Context())
	require.NoError(t, err)
	assert.Zero(t, n, "the next pass took it")

	cancel()
	<-done
	// The live one stands.
	tok, err := srv.svc.Console().SessionToken(t.Context(), live)
	require.NoError(t, err)
	assert.Equal(t, []string{store.ScopeAdmin}, tok.Scopes)
}

// With no user the start says once how the first is made; the line names a command, never a secret.
func TestWorkerSaysWhenNobodyCanSignIn(t *testing.T) {
	st := teststore.Store(t)
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, IndexInterval: time.Hour}, nil)
	logs := logSignal(make(chan string, 16))
	require.NoError(t, srv.Start(context.Background(), st, slog.New(logs)))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.RunWorker(ctx) }()
	logs.waitLog(t, "no user can sign in to the console")
	cancel()
	<-done

	// A user made behind the service: the same call at the start is silent.
	_, err := st.CreateUser(t.Context(), "alice", "not-a-hash", nil)
	require.NoError(t, err)
	srv.noteNoUser(t.Context())
	assert.Empty(t, logs, "a user exists: nothing is said")
}

// seedQueryLog puts n rows of the query log straight into its table, a
// millisecond apart, 500 rows a statement. The stamps are the fixture's: a
// millisecond is never shared, which the fold's page cut reads.
func seedQueryLog(t *testing.T, db *sql.DB, n int, ago time.Duration) {
	t.Helper()
	base := time.Now().Add(-ago)
	for lo := 0; lo < n; {
		hi := min(lo+500, n)
		var values strings.Builder
		args := make([]any, 0, 4*(hi-lo))
		for i := lo; i < hi; i++ {
			if i > lo {
				values.WriteByte(',')
			}
			fmt.Fprintf(&values, "($%d, $%d, $%d, $%d)", len(args)+1, len(args)+2, len(args)+3, len(args)+4)
			args = append(args, base.Add(-time.Duration(i)*time.Millisecond), "memory_search", "fts",
				`{"query": "fixture", "latency_ms": 1, "results": 0}`)
		}
		_, err := db.ExecContext(t.Context(), "INSERT INTO query_log (at, tool, mode, data) VALUES "+values.String(), args...)
		require.NoError(t, err)
		lo = hi
	}
}

// queryLogShape: how many rows, and the oldest and the youngest, as ages on the server's clock.
type queryLogShape struct {
	rows             int
	oldest, youngest time.Duration
}

// shapeOfQueryLog reads the log's shape in one statement.
func shapeOfQueryLog(t *testing.T, db *sql.DB) queryLogShape {
	t.Helper()
	rows, err := db.QueryContext(t.Context(),
		`SELECT (extract(epoch FROM at) * 1000)::bigint AS at_ms,
			(extract(epoch FROM now()) * 1000)::bigint AS now_ms FROM query_log`)
	require.NoError(t, err)
	defer rows.Close()
	shape := queryLogShape{}
	for rows.Next() {
		var atMs, nowMs int64
		require.NoError(t, rows.Scan(&atMs, &nowMs))
		shape.rows++
		age := time.Duration(nowMs-atMs) * time.Millisecond
		if shape.rows == 1 || age > shape.oldest {
			shape.oldest = age
		}
		if shape.rows == 1 || age < shape.youngest {
			shape.youngest = age
		}
	}
	require.NoError(t, rows.Err())
	return shape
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
			// A full page folds a thousand, and the prune deletes what the
			// watermark says was folded: one stays, the next pass folds it,
			// and no prune runs again that hour.
			lines: []string{"capsa: query log rows pruned", "capsa: query log rows folded"},
			want:  queryLogShape{rows: 1, oldest: 31 * day, youngest: 31 * day},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			st, db, _ := teststore.StoreOnDB(t)
			srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, IndexInterval: 40 * time.Millisecond, QueryLogRetentionDays: tt.retention}, nil)
			logs := logSignal(make(chan string, 64))
			require.NoError(t, srv.Start(context.Background(), st, slog.New(logs)))
			for _, s := range tt.seeded {
				seedQueryLog(t, db, s.n, s.ago)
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
			got := shapeOfQueryLog(t, db)
			assert.Equal(t, tt.want.rows, got.rows, "rows left")
			assert.WithinDuration(t, time.Time{}.Add(tt.want.oldest), time.Time{}.Add(got.oldest), tolerance, "the oldest row's age")
			assert.WithinDuration(t, time.Time{}.Add(tt.want.youngest), time.Time{}.Add(got.youngest), tolerance, "the youngest row's age")
		})
	}
}

// The worker keeps the journal as it keeps the query log: the retention deletes the rows older than
// CAPSA_JOURNAL_RETENTION_DAYS, and at 0 nothing is deleted. The line says a count, never a call.
func TestWorkerPrunesTheJournal(t *testing.T) {
	const (
		day       = 24 * time.Hour
		tolerance = time.Minute
		pruned    = "capsa: journal rows pruned count="
		// The first pass's line on a database nobody can sign in to: it is written after the retention, in the
		// one goroutine, so it says the pass came past the prune.
		passed = "capsa: no user can sign in to the console"
	)
	type seed struct {
		n   int
		ago time.Duration
	}
	for _, tt := range []struct {
		name          string
		retention     int
		seeded        []seed
		lines         []string // the worker's lines, in order, each as it is
		wantRows      int
		wantOldestAge time.Duration
	}{
		{
			name:          "90 days: a row 91 days old is deleted, one 89 days old and one written now stay",
			retention:     defaultJournalRetentionDays,
			seeded:        []seed{{3, 91 * day}, {3, 89 * day}, {1, 0}},
			lines:         []string{pruned + "3"},
			wantRows:      4,
			wantOldestAge: 89 * day,
		},
		{
			// A page of store.JournalPrunePage and ten pages a pass: a backlog over the cap is taken over
			// two passes, and the second runs on the worker's next tick — the hour's wait begins once no
			// expired row stands.
			name:          "a backlog over the cap of one pass: the next tick goes on",
			retention:     defaultJournalRetentionDays,
			seeded:        []seed{{10*store.JournalPrunePage + 1, 91 * day}, {1, 0}},
			lines:         []string{pruned + "10000", pruned + "1"},
			wantRows:      1,
			wantOldestAge: 0,
		},
		{
			name:          "0 keeps every row: the prune is off",
			retention:     0,
			seeded:        []seed{{3, 91 * day}, {3, 89 * day}, {1, 0}},
			lines:         []string{passed},
			wantRows:      7,
			wantOldestAge: 91 * day,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			st, _, _ := teststore.StoreOnDB(t)
			srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, IndexInterval: 40 * time.Millisecond, JournalRetentionDays: tt.retention}, nil)
			logs := logSignal(make(chan string, 64))
			require.NoError(t, srv.Start(context.Background(), st, slog.New(logs)))
			for _, s := range tt.seeded {
				for range s.n {
					srv.svc.Journal(t.Context(), &store.JournalEntry{At: time.Now().Add(-s.ago), TokenID: "tok_prune", Actor: "worker",
						Kind: store.JournalTool, Name: "memory_search", Status: store.JournalAnswered})
				}
			}

			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { defer close(done); _ = srv.RunWorker(ctx) }()
			for _, line := range tt.lines {
				logs.waitLog(t, line)
			}
			cancel()
			<-done
			rows, _, _, err := st.JournalPage(t.Context(), 0, 100, "", "", "")
			require.NoError(t, err)
			require.Len(t, rows, tt.wantRows, "rows left")
			assert.WithinDuration(t, time.Now().Add(-tt.wantOldestAge), rows[0].At, tolerance, "the oldest row's age")
			assert.WithinDuration(t, time.Now(), rows[len(rows)-1].At, tolerance, "the youngest row's age")
		})
	}
}

// The worker makes the normalised words of the chunks that wait for them — written while CAPSA_FTS_NORM was off —
// at its start: the pass ends with no chunk waiting, and the statistics say so before and after. With the setting
// off the pass is the service's first line and sends nothing (the service's own test holds it): the store is then
// the same, and the chunks wait as they were written.
func TestWorkerMakesTheNormalisedWordsOfTheChunksThatWait(t *testing.T) {
	st, _, _ := teststore.StoreOnDB(t)
	discard := slog.New(slog.DiscardHandler)
	off := NewServer(&Config{DatabaseURL: urlLocalDatabase}, nil)
	require.NoError(t, off.Start(context.Background(), st, discard))
	_, tok, err := off.svc.Tokens().CreateToken(t.Context(), "test", "worker", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	const content = "---\ntype: Note\n---\nРезервная копия настраивается файлом.\n"
	for _, path := range []string{"off/one", "off/two", "off/three"} {
		_, _, err = off.svc.PutConcept(t.Context(), tok, "kb", path, content)
		require.NoError(t, err)
	}
	waiting, err := st.CountChunksWithoutNorm(t.Context())
	require.NoError(t, err)
	require.Positive(t, waiting, "written with the setting off: every chunk waits")

	// On: the pass runs at start and ends with no chunk waiting.
	logs := logSignal(make(chan string, 16))
	on := NewServer(&Config{DatabaseURL: urlLocalDatabase, FTSNorm: true}, nil)
	require.NoError(t, on.Start(context.Background(), st, slog.New(logs)))
	stats, err := on.svc.Stats(t.Context())
	require.NoError(t, err)
	assert.EqualValues(t, waiting, stats.WordsWaiting, "before the pass")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = on.RunWorker(ctx) }()
	logs.waitLog(t, "normalised words made")
	now, err := st.CountChunksWithoutNorm(t.Context())
	require.NoError(t, err)
	assert.Zero(t, now, "the worker's pass ends with no chunk waiting")
	cancel()
	<-done
	stats, err = on.svc.Stats(t.Context())
	require.NoError(t, err)
	assert.Zero(t, stats.WordsWaiting, "after the pass")
}

// The worker purges the trash as it keeps the logs: with CAPSA_TRASH_DAYS naming thirty days, the concept in
// the trash whose delete is thirty-one days old goes for good — its audit row stands under the pass's actor —
// and the one deleted a moment ago stays; the line says a count and a base, never a path. A Config that names
// no day — built by hand — purges nothing.
func TestWorkerPurgesTheTrash(t *testing.T) {
	const passed = "capsa: no user can sign in to the console" // the first pass's line, written after the purge
	for _, tt := range []struct {
		name   string
		days   int
		purged bool
	}{{"thirty days: the older goes, the younger stays", 30, true}, {"no day named: nothing is purged", 0, false}} {
		t.Run(tt.name, func(t *testing.T) {
			st, db, _ := teststore.StoreOnDB(t)
			srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, IndexInterval: 40 * time.Millisecond, TrashDays: tt.days}, nil)
			logs := logSignal(make(chan string, 64))
			require.NoError(t, srv.Start(context.Background(), st, slog.New(logs)))
			ctx := t.Context()
			b, err := st.UpsertBundle(ctx, "kb", "Knowledge", "what we know", "0.3", nil)
			require.NoError(t, err)
			for _, path := range []string{"old/gone", "old/stays"} {
				sum := sha256.Sum256([]byte(path))
				in := &store.Concept{BundleID: b.ID, Path: path, Type: "Note", Title: "A note", Status: okf.StatusStable,
					Content: path, ContentHash: hex.EncodeToString(sum[:])}
				_, err := st.UpsertConceptIn(ctx, in, b, "seeder", store.WriteOptions{})
				require.NoError(t, err)
				_, err = st.TrashConcept(ctx, b.ID, path, store.WriteOptions{}, store.AuditRow{Actor: "admin:ada", Action: store.ActionConceptDelete})
				require.NoError(t, err)
			}
			_, err = db.ExecContext(ctx, `UPDATE concepts SET deleted_at = now() - interval '31 days' WHERE path = 'old/gone'`)
			require.NoError(t, err)

			run, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { defer close(done); _ = srv.RunWorker(run) }()
			logs.waitLog(t, passed)
			cancel()
			<-done
			for {
				select { // drain: no line carries a path
				case msg := <-logs:
					assert.NotContains(t, msg, "old/", "no log line carries a path")
				default:
					goto drained
				}
			}
		drained:
			rows := func(query string) int {
				var n int
				require.NoError(t, db.QueryRowContext(ctx, query).Scan(&n))
				return n
			}
			gone := rows(`SELECT count(*) FROM concepts WHERE path = 'old/gone'`)
			if tt.purged {
				assert.Zero(t, gone, "the concept older than the setting's days is purged")
				assert.Equal(t, 1, rows(`SELECT count(*) FROM audit_log WHERE action = 'concept.purge' AND data->>'actor' = 'process:trash-purge'`), "one row, under the pass's actor")
			} else {
				assert.Equal(t, 1, gone, "no day named: nothing is purged")
				assert.Zero(t, rows(`SELECT count(*) FROM audit_log WHERE action = 'concept.purge'`))
			}
			assert.Equal(t, 1, rows(`SELECT count(*) FROM concepts WHERE path = 'old/stays'`), "the concept deleted a moment ago stays")
		})
	}
}

// passNames answers the names of a list in their order.
func passNames(list []workerPass) []string {
	names := make([]string, 0, len(list))
	for _, p := range list {
		names = append(names, p.Name)
	}
	return names
}

// passNamed answers the pass of a name in a list.
func passNamed(t *testing.T, list []workerPass, name string) workerPass {
	t.Helper()
	for _, p := range list {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("no pass %q in the list", name)
	return workerPass{}
}

// The worker's passes are a list: a pass a row, in the order the worker runs them — the lease janitor first, the
// plugin's two at their places — the start's passes at the first tick alone, the indexing with a provider alone.
// The hour's six carry a stamp of their own, a field of the stamps, and run by it. A unit test: the list is built
// from a server that started nothing.
func TestTheWorkersPassesAreAList(t *testing.T) {
	every := []string{"release-expired-tasks", "expire-sessions", "deliver-webhooks", "sync-connections", "close-idle-base-stores", "fold-query-log",
		"prune-query-log", "fold-journal", "prune-journal", "prune-versions", "purge-trash", "prune-reads-weekly", "sweep-files", "reload-plugins"}
	start := []string{"relink-at-start", "fill-task-ranks", "note-no-user"}
	for _, tt := range []struct {
		name     string
		provider bool
		first    bool
		want     []string
	}{
		{"the first tick, with a provider", true, true, slices.Concat(every, start, []string{"make-normalised-words", "move-blobs", "index"})},
		{"a later tick, with a provider", true, false, slices.Concat(every, []string{"make-normalised-words", "move-blobs", "index"})},
		{"the first tick, no provider", false, true, slices.Concat(every, start, []string{"make-normalised-words", "move-blobs"})},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &server{}
			if tt.provider {
				s.embed = embedtest.NewFake(store.VectorDim)
			}
			all := s.allPasses(tt.first)
			assert.Equal(t, tt.want, passNames(all))
			assert.Len(t, slices.Compact(slices.Sorted(slices.Values(passNames(all)))), len(all), "a pass a row")
			for _, p := range all {
				assert.NotNil(t, p.Run, p.Name)
				assert.Positive(t, p.Bound, "%s: bounded", p.Name)
			}
		})
	}

	s := &server{}
	all := s.allPasses(true)
	inOrder := passNames(all)
	hourly := map[*time.Time]string{&s.stamps.queryLog: "prune-query-log", &s.stamps.journal: "prune-journal",
		&s.stamps.versions: "prune-versions", &s.stamps.trash: "purge-trash", &s.stamps.readsWeek: "prune-reads-weekly",
		&s.stamps.files: "sweep-files"}
	for _, p := range all {
		if name, ok := hourly[p.Stamp]; ok {
			assert.Equal(t, name, p.Name, "an hour's pass notes its run in its own field of the stamps")
		} else {
			assert.Nil(t, p.Stamp, "%s: a pass of every tick carries no stamp", p.Name)
		}
	}
	// The cadence by the Stamp: never ran or an hour over — due; a moment ago — not.
	now := time.Now()
	at := time.Time{}
	p := workerPass{Name: "hour's", Stamp: &at}
	assert.True(t, p.Due(now), "never ran")
	at = now.Add(-queryLogPruneInterval)
	assert.True(t, p.Due(now), "the hour over")
	at = now
	assert.False(t, p.Due(now), "ran a moment ago")
	assert.True(t, (workerPass{Name: "every tick"}).Due(now))

	// The plugin's two carry their plugin; the registry decides once, where the list is built.
	for _, p := range all {
		want := ""
		if p.Name == "release-expired-tasks" || p.Name == "fill-task-ranks" {
			want = plugin.Tasks.ID
		}
		assert.Equal(t, want, p.Plugin, p.Name)
	}
	asked := map[string]int{}
	on := withoutOff(all, func(id string) bool { asked[id]++; return true })
	off := withoutOff(all, func(string) bool { return false })
	assert.Equal(t, map[string]int{plugin.Tasks.ID: 2}, asked, "asked of the plugin's passes alone")
	assert.Equal(t, inOrder, passNames(on))
	assert.Equal(t, inOrder[0], "release-expired-tasks", "the janitor first while the plugin is on")
	assert.Equal(t, passNames(off), slices.DeleteFunc(slices.Clone(inOrder), func(n string) bool { return n == "release-expired-tasks" || n == "fill-task-ranks" }),
		"off: the plugin's two leave the list and the others stand in their order")
}

// A pass runs under its Bound: one that waits past it is cut — named once, by its name — and the walk goes on to
// the next. A failure of a pass's own is not the bound's, and the walk says nothing of it. A unit test: the bound
// is wide and the wait longer, so no machine's speed is in what is asserted.
func TestAPassRunsUnderItsBoundAndTheNextRuns(t *testing.T) {
	var logs bytes.Buffer
	s := &server{logger: slog.New(slog.NewTextHandler(&logs, nil))}
	never := make(chan struct{})
	var ran []string
	slow := workerPass{Name: "slow", Bound: time.Second, Run: func(ctx context.Context) error {
		ran = append(ran, "slow")
		select {
		case <-never:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	next := workerPass{Name: "next", Bound: time.Second, Run: func(context.Context) error { ran = append(ran, "next"); return nil }}
	own := workerPass{Name: "own", Bound: time.Second, Run: func(context.Context) error {
		ran = append(ran, "own")
		return errors.New("a failure of its own")
	}}
	for _, p := range []workerPass{slow, next, own} {
		s.runPass(t.Context(), p)
	}
	assert.Equal(t, []string{"slow", "next", "own"}, ran, "the walk goes on past a cut pass")
	assert.Contains(t, logs.String(), "capsa: a pass of the worker ran out of its bound; the loop goes on")
	assert.Contains(t, logs.String(), "pass=slow")
	assert.NotContains(t, logs.String(), "pass=next")
	assert.NotContains(t, logs.String(), "pass=own", "a failure of the pass's own is not named by the walk")
	assert.NotContains(t, logs.String(), "a failure of its own")

	// A pass whose cadence says not yet does not run at all.
	at := time.Now()
	lateRuns := 0
	late := workerPass{Name: "late", Stamp: &at, Bound: time.Second, Run: func(context.Context) error { lateRuns++; return nil }}
	s.runPass(t.Context(), late)
	assert.Zero(t, lateRuns, "not due: never run")
}
