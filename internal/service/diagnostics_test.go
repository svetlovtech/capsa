package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The rule of the port's roadmap 6.1 — not one warning of the engine on the
// path of a write and of a search — is held by this test (step H1i; found by
// H1a). The engine's diagnostics are always on (`GET /v2/diagnostics`) and
// two of their checks speak of the requests: `queries.missing_indexes` ("N
// filters scan without an index") and `queries.unbounded_scans` ("N query
// shapes read every element of a label"). They are the server's current
// state, not a ledger — a line stays until its shape runs under an index — so
// the test has a server of its own and asks the engine after every call of
// the product: the first call that leaves a line is the one named. A failure
// carries the engine's own lines.

const (
	checkMissing   = "queries.missing_indexes"
	checkUnbounded = "queries.unbounded_scans"
)

// unboundedLine is the engine's own line, as written on 2026-12-05 by
// HelixDB v0.0.21: "every Token node: 4 queries, last seen 14 s ago". The
// engine names a label, never a request.
var unboundedLine = regexp.MustCompile(`^every (\S+) node: `)

// labelWide is what `queries.unbounded_scans` may name on the paths of the
// product: a label, and the reason beside its line. A line stays while any
// read of the product makes it, so the test fails two ways: on a label that
// is not here (a read came over a whole label), and on a label of this map
// that no call made the engine name (the read is gone: the line goes with
// its reason).
var labelWide = map[string]string{
	"Bundle":  "small by nature: the relink pass at the server's start, and memory_whoami a call, read every bundle — until the latter is a count",
	"Token":   "small by nature: the tokens' listing reads the whole label, and no page of them is ever asked for",
	"Concept": "a search over every bundle with include_deprecated filters nothing — no bundle, no status (H1a, measured: 20 such searches, «every Concept node: 20»)",
}

// NoWarningOnThePathsOfAWriteAndASearch drives the product's paths through
// the service — the writes, the two searches, a listing, the feed, a claim
// and its release — and reads the engine's diagnostics after each.
func TestNoWarningOnThePathsOfAWriteAndASearch(t *testing.T) {
	c := testdb.Another(t) // a server of the test's own: the diagnostics are a server's state
	fake := embed.NewFake(testdb.DefaultDim)
	svc := New(store.New(c), fake, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	ctx := t.Context()
	reader := token(t, svc, store.ScopeRead)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	fromTheStart := int64(0)

	const path = "notes/deploy"
	notes := func(body string) string { return "---\ntype: Note\ntitle: deploy\n---\n" + body + "\n" }
	search := func(q *Query, mode string) error {
		res, err := svc.Search(ctx, reader, q)
		if err != nil {
			return err
		}
		if res.Mode != mode {
			return fmt.Errorf("the search answered mode %s, %s was asked for", res.Mode, mode)
		}
		return nil
	}
	words := func(q *Query) error {
		// The word search is the fallback: a query vector that cannot be made.
		fake.Err = errors.New("the provider is down for this one call")
		defer func() { fake.Err = nil }()
		return search(q, "fts")
	}

	steps := []struct {
		name string
		call func() error
	}{
		{"a bundle is made", func() error { _, err := svc.CreateBundle(ctx, "admin", "kb", "", ""); return err }},
		{"a put", func() error {
			_, _, err := svc.PutConcept(ctx, writer, "kb", path, notes("Деплой идёт через ansible."))
			return err
		}},
		{"an update", func() error {
			_, _, err := svc.PutConcept(ctx, writer, "kb", path, notes("Деплой идёт через ansible и docker."))
			return err
		}},
		{"a section edit", func() error {
			_, _, err := svc.EditConcept(ctx, writer, "kb", path, &Edit{Section: fixtureNotes, Content: "One more line.", Append: true})
			return err
		}},
		{"a search by words", func() error { return words(&Query{Text: fixtureDeployAnsibleRu, Bundle: "kb"}) }},
		{"a search by vector", func() error { return search(&Query{Text: "docker", Bundle: "kb"}, "vector") }},
		{"a second concept, deprecated", func() error {
			if _, _, err := svc.PutConcept(ctx, writer, "kb", "notes/old", notes("Старый путь.")); err != nil {
				return err
			}
			_, err := svc.DeprecateConcept(ctx, writer, "kb", "notes/old", "")
			return err
		}},
		{"a search over every bundle with include_deprecated, by words", func() error {
			return words(&Query{Text: "путь", IncludeNotCurrent: true})
		}},
		{"a search over every bundle with include_deprecated, by vector", func() error {
			return search(&Query{Text: "старый", IncludeNotCurrent: true}, "vector")
		}},
		{"a get", func() error { _, err := svc.GetConcept(ctx, reader, "kb", path); return err }},
		{"a listing", func() error { _, err := svc.ListConcepts(ctx, reader, "kb", "", false); return err }},
		{"a page of the listing", func() error { _, err := svc.ListConceptsPage(ctx, reader, "kb", "", "", 10, false); return err }},
		{"the feed, at the head", func() error { _, err := svc.Changes(ctx, reader, nil, "", 100); return err }},
		{"the feed, from the start", func() error { _, err := svc.Changes(ctx, reader, &fromTheStart, "kb", 100); return err }},
		{"a task is created", func() error {
			_, err := svc.TaskCreate(ctx, writer, "kb", TaskInput{Path: "tasks/t", Title: "t"})
			return err
		}},
		{"a claim", func() error { _, err := svc.ClaimTask(ctx, writer, "kb", "tasks/t", ""); return err }},
		{"its release", func() error { _, err := svc.ReleaseTask(ctx, writer, "kb", "tasks/t", ""); return err }},
		{"the bundles' listing, the read of memory_whoami", func() error { _, err := svc.ListBundles(ctx); return err }},
		{"the indexing, the strip's pair", func() error { _, _, _, err := svc.Indexing(ctx); return err }},
		{"the tokens' listing", func() error { _, err := svc.ListTokens(ctx); return err }},
		{"the relink pass", func() error { _, _, err := svc.RelinkAll(ctx); return err }},
		{"the statistics", func() error { _, err := svc.Stats(ctx); return err }},
		{"the recent queries", func() error { _, err := svc.RecentQueries(ctx, 10); return err }},
		{"an episode is remembered", func() error { _, err := svc.Remember(ctx, writer, "kb", "a note"); return err }},
		{"the inbox", func() error { _, err := svc.Inbox(ctx, reader, "kb", 0, 10); return err }},
		{"the indexer's pass", func() error { _, err := svc.IndexPass(ctx, 10); return err }},
		{"the episodes' pass", func() error { _, err := svc.EmbedEpisodes(ctx, 10); return err }},
	}

	named := map[string]bool{}
	for _, step := range steps {
		require.NoError(t, step.call(), step.name)
		quiet(ctx, t, c, step.name, named)
	}
	for label, reason := range labelWide {
		assert.True(t, named[label], "the allowlist carries %q (%s), and no call of this test made the engine name it: the line goes", label, reason)
	}

	// The control: two shapes the product does not send — an equality on a
	// property no index covers, and a page over a whole label. The engine
	// names both, so its silence above is the product's.
	_, err := svc.repo.Rows(ctx, store.NewPage(helixdb.LabelConcept).Eq("version", 1).Limit(0).Props("path"))
	require.NoError(t, err)
	_, err = svc.repo.Rows(ctx, store.NewPage(helixdb.LabelVersion).Limit(0).Props("version"))
	require.NoError(t, err)
	missing, unbounded := engineLines(ctx, t, c)
	assert.Contains(t, strings.Join(missing, "\n"), "Concept.version", "the control's filter is named:\n%s", strings.Join(missing, "\n"))
	assert.Contains(t, strings.Join(unbounded, "\n"), "every Version node", "the control's page is named:\n%s", strings.Join(unbounded, "\n"))
}

// quiet is the rule, asked of the engine after one call: `missing_indexes`
// is `pass` — nothing filters without an index — and `unbounded_scans` names
// no label the allowlist carries no reason for. A failure carries the
// engine's own lines; the labels the allowlist names are noted in named.
func quiet(ctx context.Context, t *testing.T, c *helixdb.Client, step string, named map[string]bool) {
	t.Helper()
	missing, unbounded := engineLines(ctx, t, c)
	if len(missing) > 0 {
		t.Errorf("after %s: %s is not pass — the engine's own lines:\n%s", step, checkMissing, strings.Join(missing, "\n"))
	}
	for _, line := range unbounded {
		m := unboundedLine.FindStringSubmatch(line)
		if m == nil {
			t.Errorf("after %s: a line of %s this test cannot read: %q", step, checkUnbounded, line)
			continue
		}
		_, ok := labelWide[m[1]]
		if !ok {
			t.Errorf("after %s: a read over the whole %s label, and the allowlist carries no reason for it — the engine's own line: %q", step, m[1], line)
			continue
		}
		named[m[1]] = true
	}
}

// engineLines is what the engine wrote in the two checks that speak of the
// requests: the lines of `queries.missing_indexes` and of
// `queries.unbounded_scans` — none when a check is `pass` (its detail is
// then the engine's own sentence, «No unbounded scan in 86 recent queries»).
// The other checks are no business of these tests: an in-memory test server
// always warns about its storage.
func engineLines(ctx context.Context, t *testing.T, c *helixdb.Client) (missing, unbounded []string) {
	t.Helper()
	checks, err := c.Diagnostics(ctx)
	require.NoError(t, err)
	seen := map[string]bool{}
	for _, ch := range checks {
		switch ch.ID {
		case checkMissing:
			seen[checkMissing] = true
			if ch.Status != "pass" {
				missing = append(missing, ch.Summary)
				missing = append(missing, linesOf(ch.Detail)...)
			}
		case checkUnbounded:
			seen[checkUnbounded] = true
			if ch.Status != "pass" {
				unbounded = append(unbounded, linesOf(ch.Detail)...)
			}
		}
	}
	require.True(t, seen[checkMissing] && seen[checkUnbounded], "the server's diagnostics carry both checks that speak of the requests")
	return missing, unbounded
}

// linesOf splits a check's detail into its lines, empty ones dropped.
func linesOf(detail string) []string {
	var out []string
	for line := range strings.Lines(detail) {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}
