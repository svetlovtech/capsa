package service

import (
	"database/sql"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// markerOfContent stands in the tests for what a parameter of capsa's statements is: a concept's body and a
// search's text. It is stored and searched as the product does it — the service's PutConcept and Search.
const markerOfContent = "qzx7-marker-of-content-4e1d9b"

// The two statements of the store that take the marker as a parameter: the chunk's insert on a write and the word
// search. A logged plan is known by the first line of its query text.
const (
	chunksInsert = "INSERT INTO chunks"
	wordSearch   = "SELECT k.ord"
)

// The log may take a moment to show a plan: the server writes it when the statement has answered, and a
// container's is read through Docker. The log is at rest when two readings a pause apart are the same.
const (
	plansWait  = 15 * time.Second
	plansPause = 100 * time.Millisecond
)

// What a case gives its database before the store opens its pool. Each is a constant text and names its database
// through the server: nothing is made of parts here.
const (
	// logEveryPlan has auto_explain log the plan of every statement, whatever its duration.
	logEveryPlan = `DO $$ BEGIN EXECUTE format('ALTER DATABASE %I SET auto_explain.log_min_duration = 0', current_database()); END $$`
	// customPlans has the planner make a custom plan — the parameters' values for constants — at every run.
	customPlans = `DO $$ BEGIN EXECUTE format('ALTER DATABASE %I SET plan_cache_mode = force_custom_plan', current_database()); END $$`
	// genericPlans has the planner make one generic plan, its parameters left as written.
	genericPlans = `DO $$ BEGIN EXECUTE format('ALTER DATABASE %I SET plan_cache_mode = force_generic_plan', current_database()); END $$`
)

// The settings the tests' server is started with, as every start of the image's server in the repository has them.
const (
	shippedLibraries = "pg_textsearch,pg_stat_statements,auto_explain"
	// shippedOff is auto_explain.log_min_duration: PostgreSQL's own default, the module loaded and off.
	shippedOff = "-1"
	// shippedGuard is auto_explain.log_parameter_max_length: the Query Parameters line is written to nothing.
	shippedGuard = "0"
)

// The server's log and pg_stat_statements carry no parameter of capsa's statements under the shipped settings:
// pg_stat_statements is on, auto_explain is loaded and off, and its guard stands. The two other cases turn the
// module on, so that nobody turns it on lightly. auto_explain.log_parameter_max_length governs the
// «Query Parameters:» line alone (contrib/auto_explain/auto_explain.c, REL_17_STABLE, read on 2026-12-11): a plan
// is printed as it was made, and a custom plan holds a parameter's value as a constant — to_bm25query($1, $2)
// folds into one, and the search's text is in the plan. A generic plan prints a parameter as written.
//
// The settings are the database's, given before the store opens its pool: a session reads them when it starts, and
// a session's own SET reaches that session alone. Every case skips on an adopted server (DATABASE_URL), whose log
// is not read and whose settings are its administrator's.
func TestServerLogAndStatementsCarryNoParameter(t *testing.T) {
	t.Run("the shipped settings: three libraries, log_min_duration -1, the guard 0", func(t *testing.T) {
		log, db := storeAndSearchTheMarker(t)
		requireSettings(t, db, setting{"shared_preload_libraries", shippedLibraries},
			setting{"auto_explain.log_min_duration", shippedOff}, setting{"auto_explain.log_parameter_max_length", shippedGuard},
			setting{"plan_cache_mode", "auto"})
		require.Empty(t, loggedPlans(log), "auto_explain is off: no plan is written")
		require.False(t, strings.Contains(log, markerOfContent),
			"the marker of a write and of a search is in the server's log")
		require.Zero(t, statementsHolding(t, db, markerOfContent), "a statement's text in pg_stat_statements holds it")
		require.NotZero(t, statementsHolding(t, db, "to_bm25query("),
			"the word search is counted there: the store's statements are the view's, and the case can fail")
	})

	t.Run("auto_explain on, custom plans: the search's text is in its plan", func(t *testing.T) {
		log, db := storeAndSearchTheMarker(t, logEveryPlan, customPlans)
		requireSettings(t, db, setting{"auto_explain.log_min_duration", "0"},
			setting{"auto_explain.log_parameter_max_length", shippedGuard}, setting{"plan_cache_mode", "force_custom_plan"})
		plan, in := planIn(log, wordSearch)
		require.True(t, in, "the word search's plan is in the log")
		require.True(t, strings.Contains(plan.body, markerOfContent),
			"the search's text is in its plan: a constant of a custom plan")
		require.False(t, strings.Contains(log, "Query Parameters:"), "the guard: that line is written to nothing")
		require.Zero(t, statementsHolding(t, db, markerOfContent), "a statement's text in pg_stat_statements holds it")
	})

	// Measured on 2026-12-11 on the image's server (PostgreSQL 17.12): a generic plan prints to_bm25query($1, $2)
	// as written, and no value of a parameter is under the plan.
	t.Run("auto_explain on, generic plans: no value is in a plan", func(t *testing.T) {
		log, db := storeAndSearchTheMarker(t, logEveryPlan, genericPlans)
		requireSettings(t, db, setting{"auto_explain.log_min_duration", "0"},
			setting{"auto_explain.log_parameter_max_length", shippedGuard}, setting{"plan_cache_mode", "force_generic_plan"})
		plan, in := planIn(log, wordSearch)
		require.True(t, in, "the word search's plan is in the log")
		require.True(t, strings.Contains(plan.body, "to_bm25query($1, $2)"), "the plan prints the parameters as written")
		require.False(t, strings.Contains(log, markerOfContent), "the marker of a write and of a search is in the server's log")
		require.Zero(t, statementsHolding(t, db, markerOfContent), "a statement's text in pg_stat_statements holds it")
	})
}

// setting is a server's setting and the value a case expects on a session that starts under it.
type setting struct{ name, value string }

// requireSettings reads the settings on sessions that start now and requires each value.
func requireSettings(t *testing.T, db *sql.DB, want ...setting) {
	t.Helper()
	for _, s := range want {
		require.Equal(t, s.value, settingOf(t, db, s.name), s.name)
	}
}

// settingOf is a setting's value on a session that starts now. A session reads a database's settings when it
// starts, so the answer is what the store's sessions run under too.
func settingOf(t *testing.T, db *sql.DB, name string) string {
	t.Helper()
	var value string
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT current_setting($1)`, name).Scan(&value))
	return value
}

// storeAndSearchTheMarker makes a database, gives it the settings before the store opens its pool, stores a note
// whose body carries the marker and searches for the marker — the service's PutConcept and Search, both taking it
// as a parameter. It answers the part of the server's log written since the store opened, at rest: with the module
// on, the part holds the plan of every statement that took the marker, so a case's «not in the log» can fail. And a
// pool to the database.
func storeAndSearchTheMarker(t *testing.T, settings ...string) (string, *sql.DB) {
	t.Helper()
	p := testdb.NewPG(t)
	before, found := p.ServerLog(t)
	if !found {
		t.Skipf("testdb: the server's log is not read: an adopted server (DATABASE_URL) carries what its administrator wrote")
	}
	db := p.DB(t)
	for _, extension := range []string{"vector", "pg_textsearch", "pg_stat_statements"} {
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION `+extension)
		require.NoError(t, err, extension)
	}
	for _, s := range settings {
		_, err := db.ExecContext(t.Context(), s)
		require.NoError(t, err, s)
	}
	// A pool made now opens its sessions after the settings: the readings are the store's.
	fresh := p.DB(t)
	svc := New(teststore.StoreOnDSN(t, p.URL), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, fixtureOps, "notes/marker",
		"---\ntype: Note\n---\n# A note\n\nThe marker is here: "+markerOfContent+".\n")
	require.NoError(t, err)
	res, err := svc.Search(t.Context(), writer, &Query{Text: markerOfContent, Bundle: fixtureOps})
	require.NoError(t, err)
	require.Equal(t, ftsMode, res.Mode, "no provider: the word search answers alone")
	require.Len(t, res.Hits, 1, "the note is found by its marker")
	if len(settings) == 0 {
		return settledLog(t, p, before), fresh
	}
	return settledLog(t, p, before, chunksInsert, wordSearch), fresh
}

// settledLog waits until the server's log is at rest — and holds the plan of every statement asked for — and
// answers what was written since an earlier reading. A failure says how many plans are missing and never quotes
// the log.
func settledLog(t *testing.T, p *testdb.PG, before string, statements ...string) string {
	t.Helper()
	last := ""
	for deadline := time.Now().Add(plansWait); time.Now().Before(deadline); {
		log := logSince(t, p, before)
		if log == last && logHoldsPlans(log, statements...) {
			return log
		}
		last = log
		time.Sleep(plansPause)
	}
	t.Fatalf("the plans of %d statements are not in the server's log", len(statements))
	return ""
}

// logSince is what the server wrote after an earlier reading: the part a case is answerable for. A log grows at
// its end; a reading that is not the start of the next one answers the whole.
func logSince(t *testing.T, p *testdb.PG, before string) string {
	t.Helper()
	log, found := p.ServerLog(t)
	require.True(t, found, "the server's log is read")
	if strings.HasPrefix(log, before) {
		return log[len(before):]
	}
	return log
}

// loggedPlan is one plan auto_explain wrote: the first line of the query's text, and the whole of it under the
// plan's title.
type loggedPlan struct {
	text string
	body string
}

// loggedPlans reads the plans out of a server's log: each begins with a line ending in «plan:», and what is under
// it begins with a tab.
func loggedPlans(log string) []loggedPlan {
	var plans []loggedPlan
	open := false
	for line := range strings.SplitSeq(log, "\n") {
		switch {
		case strings.HasSuffix(line, " plan:"):
			plans = append(plans, loggedPlan{})
			open = true
		case open && strings.HasPrefix(line, "\t"):
			plan := &plans[len(plans)-1]
			plan.body += line + "\n"
			if _, text, in := strings.Cut(line, "Query Text: "); in {
				plan.text = text
			}
		default:
			open = false
		}
	}
	return plans
}

// logHoldsPlans says whether the log holds the plan of every statement, known by the first line of its query text.
func logHoldsPlans(log string, statements ...string) bool {
	for _, statement := range statements {
		if _, in := planIn(log, statement); !in {
			return false
		}
	}
	return true
}

// planIn is the plan of a statement — the first line of its query text — in a server's log.
func planIn(log, statement string) (loggedPlan, bool) {
	for _, plan := range loggedPlans(log) {
		if strings.HasPrefix(plan.text, statement) {
			return plan, true
		}
	}
	return loggedPlan{}, false
}

// statementsHolding is how many statements pg_stat_statements counted whose text holds the needle. The needle is a
// parameter of the test's own statement too: it is written nowhere by it.
func statementsHolding(t *testing.T, db *sql.DB, needle string) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRowContext(t.Context(),
		`SELECT count(*) FROM pg_stat_statements WHERE strpos(query, $1) > 0`, needle).Scan(&n))
	return n
}
