package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The files of a retirement by a filter: notes under facts/ with tags, a playbook, a stale one, one with a source,
// a task and one deprecated already.
var deprecateFiles = map[string]string{
	"facts/alpha": "---\ntype: Note\ntitle: Alpha\ntags: [geo]\n---\nalpha\n",
	"facts/beta":  "---\ntype: Note\ntitle: Beta\ntags: [geo, old]\n---\nbeta\n",
	"facts/stale": "---\ntype: Note\ntitle: Stale\ntags: [old]\nstale_after: 2000-01-01\n---\nstale\n",
	"facts/src":   "---\ntype: Note\ntitle: Src\nsources:\n  - resource: https://example.org/a\n    note: first\n---\nsrc\n",
	"howto/run":   "---\ntype: Playbook\ntitle: Run\ntags: [old]\n---\nrun\n",
	"tasks/one":   "---\ntype: Task\ntitle: One\nstatus: open\ntags: [old]\n---\ndo it\n",
	"old/gone":    "---\ntype: Note\ntitle: Gone\nstatus: deprecated\ntags: [old]\n---\ngone\n",
}

// seedDeprecate stores the files in a fixed order, then n plain notes under many/, numbered — more than the answer names.
func seedDeprecate(t *testing.T, svc *Service, tok *store.Token, slug string, n int) {
	t.Helper()
	for _, p := range []string{"old/gone", "tasks/one", "facts/alpha", "facts/beta", "facts/stale", "facts/src", "howto/run"} {
		_, _, err := svc.PutConcept(t.Context(), tok, slug, p, deprecateFiles[p])
		require.NoError(t, err)
	}
	for i := range n {
		_, _, err := svc.PutConcept(t.Context(), tok, slug, fmt.Sprintf("many/%02d", i), fmt.Sprintf("---\ntype: Note\ntitle: Many %d\n---\nmany\n", i))
		require.NoError(t, err)
	}
}

// The dry run: the count and the first paths by every argument of the filter, alone and combined; a Task and a
// concept deprecated already are outside; nothing is written and no audit row is made.
func TestDeprecateManyDryRun(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	seedDeprecate(t, svc, writer, f.slug, 25)
	future := time.Now().Add(time.Hour).UTC()
	for _, tc := range []struct {
		name   string
		q      Query
		count  int
		paths  []string
		trunci bool
	}{
		{"a path prefix", Query{PathPrefix: "facts/"}, 4, []string{"facts/alpha", "facts/beta", "facts/src", "facts/stale"}, false},
		{"a type", Query{Type: "Note"}, 29, []string{"facts/alpha", "facts/beta", "facts/src", "facts/stale", "many/00", "many/01", "many/02", "many/03", "many/04", "many/05", "many/06", "many/07", "many/08", "many/09", "many/10", "many/11", "many/12", "many/13", "many/14", "many/15"}, true},
		{"a tag, any of them", Query{Tags: []string{"old"}}, 3, []string{"facts/beta", "facts/stale", "howto/run"}, false},
		{"a tag, all of them", Query{Tags: []string{"geo", "old"}, TagsAll: true}, 1, []string{"facts/beta"}, false},
		{"the stale alone", Query{Stale: store.StaleOnly}, 1, []string{"facts/stale"}, false},
		{"a source", Query{Source: "https://example.org/"}, 1, []string{"facts/src"}, false},
		{"an excluded prefix", Query{ExcludePathPrefixes: []string{"facts/", "many/"}}, 1, []string{"howto/run"}, false},
		{"the first write after a time to come: nothing, an empty array", Query{CreatedAfter: future}, 0, []string{}, false},
		{"the first write before a time to come: every one", Query{CreatedBefore: future}, 30, []string{"facts/alpha", "facts/beta", "facts/src", "facts/stale", "howto/run", "many/00", "many/01", "many/02", "many/03", "many/04", "many/05", "many/06", "many/07", "many/08", "many/09", "many/10", "many/11", "many/12", "many/13", "many/14"}, true},
		{"a prefix and a tag", Query{PathPrefix: "facts/", Tags: []string{"geo"}}, 2, []string{"facts/alpha", "facts/beta"}, false},
		{"a frontmatter key", Query{Where: map[string]string{"type": "Playbook"}}, 1, []string{"howto/run"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(auditEntries(t, repo))
			tc.q.Bundle = f.slug
			res, err := svc.DeprecateMany(t.Context(), writer, &tc.q, false)
			require.NoError(t, err)
			assert.Equal(t, &deprecateManyResult{Bundle: f.slug, Count: tc.count, Paths: tc.paths, Truncated: tc.trunci, Cap: deprecateCap}, res)
			assert.Equal(t, before, len(auditEntries(t, repo)), "a dry run writes no audit row")
			for p := range deprecateFiles {
				assert.Equal(t, 1, mustGet(t, svc, writer, f.slug, p).Version, p)
			}
		})
	}
}

// The confirm: every concept the filter keeps is deprecated through the one write — its version and its own row —
// in the listing's order; a Task and a concept deprecated already are never written; the same confirm again writes
// nothing and counts what stood deprecated.
func TestDeprecateManyConfirm(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	seedDeprecate(t, svc, writer, f.slug, 0)
	before := len(auditEntries(t, repo))
	q := &Query{Bundle: f.slug, Tags: []string{"old"}}
	res, err := svc.DeprecateMany(t.Context(), writer, q, true)
	require.NoError(t, err)
	assert.Equal(t, &deprecateManyResult{Bundle: f.slug, Deprecated: 3, Already: 1, Paths: []string{"facts/beta", "facts/stale", "howto/run"}}, res,
		"three written; the one deprecated before the confirm is counted and written no more")
	assert.Equal(t, before+3, len(auditEntries(t, repo)), "each concept its own row, and no row of the run")
	for _, p := range []string{"facts/beta", "facts/stale", "howto/run"} {
		v := mustGet(t, svc, writer, f.slug, p)
		assert.Equal(t, 2, v.Version, p)
		assert.Equal(t, "deprecated", v.Status, p)
		assert.Equal(t, "", v.SupersededBy, p)
		assert.NotNil(t, auditOf(auditEntries(t, repo), store.ActionConceptDeprecate, p), p)
	}
	assert.Equal(t, 1, mustGet(t, svc, writer, f.slug, "tasks/one").Version, "a Task is never deprecated")
	assert.Equal(t, 1, mustGet(t, svc, writer, f.slug, "old/gone").Version, "deprecated already: written no more")

	again, err := svc.DeprecateMany(t.Context(), writer, q, true)
	require.NoError(t, err)
	assert.Equal(t, &deprecateManyResult{Bundle: f.slug, Already: 4, Paths: []string{}}, again, "the three written and the one deprecated before")
	assert.Equal(t, before+3, len(auditEntries(t, repo)), "the second confirm writes nothing")
}

// The refusals: no filter named, the type Task, a token without write, a bundle the token may not touch and an
// unknown one — each writes nothing.
func TestDeprecateManyRefusals(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	seedDeprecate(t, svc, writer, f.slug, 0)
	_, restricted, err := svc.tokens.CreateToken(t.Context(), "agent", "deprecate-restricted", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	b, err := svc.bundle(t.Context(), f.slug)
	require.NoError(t, err)
	own, foreign := *restricted, *restricted
	own.BundleIDs, foreign.BundleIDs = []string{b.ID}, []string{"another-base"}
	readonly := tokenWithoutWrite(t, svc, writer)
	before := len(auditEntries(t, repo))
	for _, tc := range []struct {
		name string
		tok  *store.Token
		q    Query
	}{
		{"no filter named", writer, Query{}},
		{"the type Task", writer, Query{Type: "Task"}},
		{"the type Task under a prefix", writer, Query{Type: "Task", PathPrefix: "tasks/"}},
		{"a token without write", readonly, Query{PathPrefix: "facts/"}},
		{"a bundle the token may not touch", &foreign, Query{PathPrefix: "facts/"}},
		{"an unknown bundle", writer, Query{Bundle: "nowhere", PathPrefix: "facts/"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.q.Bundle == "" {
				tc.q.Bundle = f.slug
			}
			_, err := svc.DeprecateMany(t.Context(), tc.tok, &tc.q, true)
			require.Error(t, err)
			_, err = svc.DeprecateMany(t.Context(), tc.tok, &tc.q, false)
			require.Error(t, err, "the dry run is refused alike")
		})
	}
	assert.Equal(t, before, len(auditEntries(t, repo)), "a refusal writes no audit row")
	assert.Equal(t, 1, mustGet(t, svc, writer, f.slug, "facts/alpha").Version)
	// A token restricted to the bundle's own sees it alone.
	res, err := svc.DeprecateMany(t.Context(), &own, &Query{Bundle: f.slug, PathPrefix: "facts/"}, false)
	require.NoError(t, err)
	assert.Equal(t, 4, res.Count)
}

// A filter past the service's bounds is refused before the listing, as a search refuses it: an excluded path that
// is empty or over MaxFilterRunes characters, more of them than MaxFilterPrefixes, a source over MaxFilterRunes —
// the dry run and the confirm alike, the parameter named and never the value, and nothing written.
func TestDeprecateManyRefusesAFilterPastItsBounds(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	seedDeprecate(t, svc, writer, f.slug, 0)
	before := len(auditEntries(t, repo))
	over := strings.Repeat("s", MaxFilterRunes+1)
	many := make([]string, MaxFilterPrefixes+1)
	for i := range many {
		many[i] = "facts/"
	}
	for _, c := range []struct {
		name   string
		q      Query
		needle string
	}{
		{"an excluded path that is empty", Query{PathPrefix: "facts/", ExcludePathPrefixes: []string{""}}, "exclude_path_prefixes"},
		{"more excluded paths than are taken", Query{PathPrefix: "facts/", ExcludePathPrefixes: many}, "exclude_path_prefixes"},
		{"an excluded path over the bound", Query{PathPrefix: "facts/", ExcludePathPrefixes: []string{over}}, "exclude_path_prefixes"},
		{"a source over the bound", Query{PathPrefix: "facts/", Source: over}, "source"},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.q.Bundle = f.slug
			_, err := svc.DeprecateMany(t.Context(), writer, &c.q, true)
			require.ErrorIs(t, err, ErrInvalidFilter, "the confirm is refused")
			assert.Contains(t, err.Error(), c.needle, "the parameter is named")
			assert.NotContains(t, err.Error(), over, "never the value")
			_, err = svc.DeprecateMany(t.Context(), writer, &c.q, false)
			assert.ErrorIs(t, err, ErrInvalidFilter, "the dry run is refused alike")
		})
	}
	assert.Equal(t, before, len(auditEntries(t, repo)), "a refusal writes no audit row")
	assert.Equal(t, 1, mustGet(t, svc, writer, f.slug, "facts/alpha").Version)
}

// The cap: a filter that keeps more than deprecateCap is refused before anything is written; one that keeps exactly
// the cap is written whole.
func TestDeprecateManyCap(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	for i := range deprecateCap + 1 {
		_, _, err := svc.PutConcept(t.Context(), writer, f.slug, fmt.Sprintf("many/%03d", i), fmt.Sprintf("---\ntype: Note\ntitle: Many %d\n---\nmany\n", i))
		require.NoError(t, err)
	}
	before := len(auditEntries(t, repo))
	q := &Query{Bundle: f.slug, PathPrefix: "many/"}
	dry, err := svc.DeprecateMany(t.Context(), writer, q, false)
	require.NoError(t, err)
	assert.Equal(t, deprecateCap+1, dry.Count)
	assert.Equal(t, deprecateCap, dry.Cap)
	_, err = svc.DeprecateMany(t.Context(), writer, q, true)
	require.ErrorIs(t, err, errTooManyToDeprecate)
	assert.Contains(t, err.Error(), fmt.Sprintf("%d concepts stand in the filter; the cap is %d — name a narrower filter", deprecateCap+1, deprecateCap))
	assert.Equal(t, before, len(auditEntries(t, repo)), "refused before anything is written")

	res, err := svc.DeprecateMany(t.Context(), writer, &Query{Bundle: f.slug, PathPrefix: "many/0"}, true)
	require.NoError(t, err)
	assert.Equal(t, 100, res.Deprecated, "the first hundred, all under one prefix")
	assert.Nil(t, res.Stopped)
	assert.Len(t, res.Paths, deprecateShown)
	assert.Equal(t, before+100, len(auditEntries(t, repo)))
}

// deprecateRaceStore stands between the confirm's listing and its writes: once, after the listing answered, it does
// what another writer may — through the service, as a writer does —; and armed after a write, it makes the view's
// read after that write fail once, and with breakRows the first read of a row after it too. Every other method is
// the store's own.
type deprecateRaceStore struct {
	store.Store
	afterListing func()
	armed        bool
	breakRows    bool
	rowArmed     bool
	// loseAnswer makes the next write of a deprecation answer as a commit whose answer did not arrive: the store's
	// own write stands when writeThrough is set, and a result — Changed, as the store once answered beside a
	// failed commit — comes back beside the error, where nobody reads it.
	loseAnswer   bool
	writeThrough bool
}

// errAnswerLost is a store call that failed with its answer lost: the commit may have stood or not.
var errAnswerLost = errors.New("the connection closed before the commit's answer")

func (d *deprecateRaceStore) ListConceptPaths(ctx context.Context, f *store.Filter, limit int) ([]store.PathRow, int, error) {
	rows, count, err := d.Store.ListConceptPaths(ctx, f, limit)
	if d.afterListing != nil {
		once := d.afterListing
		d.afterListing = nil
		once()
	}
	return rows, count, err
}

func (d *deprecateRaceStore) ListNeighbors(ctx context.Context, conceptID int64) ([]store.Neighbor, error) {
	if d.armed {
		d.armed = false
		return nil, errors.New("the view's read broke")
	}
	return d.Store.ListNeighbors(ctx, conceptID)
}

func (d *deprecateRaceStore) StoredConceptOf(ctx context.Context, b *store.Bundle, path string) (*store.Concept, error) {
	if d.rowArmed {
		d.rowArmed = false
		return nil, errors.New("the row's read broke")
	}
	return d.Store.StoredConceptOf(ctx, b, path)
}

func (d *deprecateRaceStore) UpsertConceptIn(ctx context.Context, c *store.Concept, b *store.Bundle, actor string, o store.WriteOptions) (store.UpsertConceptResult, error) { //nolint:gocritic // the store's own signature takes the options by value
	if d.loseAnswer && o.Audit != nil && o.Audit.Action == store.ActionConceptDeprecate {
		d.loseAnswer = false
		if d.writeThrough {
			_, _ = d.Store.UpsertConceptIn(ctx, c, b, actor, o)
		}
		return store.UpsertConceptResult{Changed: true, Version: c.Version + 1}, errAnswerLost
	}
	res, err := d.Store.UpsertConceptIn(ctx, c, b, actor, o)
	if err == nil && o.Audit != nil && o.Audit.Action == store.ActionConceptDeprecate {
		d.armed = true
		d.rowArmed = d.breakRows
	}
	return res, err
}

// A confirm meets what changed since its listing: a concept replaced by a Task is not written and the run stops
// there, naming the path and the task tools' sentence; a concept replaced by another version stops it with the
// conflict; what stands before the stopped path in the listing's order was written, what stands after was not.
func TestDeprecateManyStopsAtWhatChangedSinceTheListing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(svc *Service, writer *store.Token, slug string)
		reason string
	}{
		{"a Task met under a path", func(svc *Service, writer *store.Token, slug string) {
			_, _, err := svc.PutConcept(t.Context(), writer, slug, "facts/stale", "---\ntype: Task\ntitle: Stale\nstatus: open\n---\ndo it\n")
			require.NoError(t, err)
		}, "a task's status is the task tools' to write"},
		{"a concept replaced by another version", func(svc *Service, writer *store.Token, slug string) {
			_, _, err := svc.PutConcept(t.Context(), writer, slug, "facts/stale", "---\ntype: Note\ntitle: Stale\ntags: [old]\n---\nchanged since\n")
			require.NoError(t, err)
		}, "version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, writer, repo, f := newEditor(t)
			seedDeprecate(t, svc, writer, f.slug, 0)
			race := &deprecateRaceStore{Store: repo, afterListing: func() { tc.change(svc, writer, f.slug) }}
			svc.repo = race
			res, err := svc.DeprecateMany(t.Context(), writer, &Query{Bundle: f.slug, Tags: []string{"old"}}, true)
			require.NoError(t, err)
			require.NotNil(t, res.Stopped, "the run stops at the changed concept")
			assert.Equal(t, "facts/stale", res.Stopped.Path)
			assert.Contains(t, res.Stopped.Reason, tc.reason)
			assert.NotContains(t, res.Stopped.Reason, "did not arrive", "a refusal says in its own words that nothing was written")
			assert.Equal(t, []string{"facts/beta"}, res.Paths, "the one before it in the listing's order was written")
			assert.Equal(t, 1, res.Deprecated)
			assert.Equal(t, 1, res.Already, "the one deprecated before the confirm is counted by its status")
			// The concept after the stopped one was not written.
			after := mustGet(t, svc, writer, f.slug, "howto/run")
			assert.Equal(t, 1, after.Version)
			assert.Equal(t, okf.StatusStable, after.Status, "the status it stands at")
		})
	}
}

// A write the store committed is written, whatever became of the view read after it and of a row's read: known by
// the store's own result, never by a later read — counted in deprecated, named in paths, and the run goes on.
func TestDeprecateManyCountsACommittedWriteWhoseViewFailed(t *testing.T) {
	for _, tc := range []struct {
		name      string
		breakRows bool
	}{
		{"the view's read fails", false},
		{"the view's read fails and a row's read after it", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, writer, repo, f := newEditor(t)
			seedDeprecate(t, svc, writer, f.slug, 0)
			svc.repo = &deprecateRaceStore{Store: repo, breakRows: tc.breakRows}
			res, err := svc.DeprecateMany(t.Context(), writer, &Query{Bundle: f.slug, Tags: []string{"old"}}, true)
			require.NoError(t, err)
			assert.Nil(t, res.Stopped, "the run went on")
			assert.Equal(t, 3, res.Deprecated, "the write whose view failed counts as written")
			assert.Equal(t, []string{"facts/beta", "facts/stale", "howto/run"}, res.Paths)
			assert.Equal(t, 1, res.Already)
			for _, p := range []string{"facts/beta", "facts/stale", "howto/run"} {
				v := mustGet(t, svc, writer, f.slug, p)
				assert.Equal(t, "deprecated", v.Status, p)
				assert.Equal(t, 2, v.Version, p)
			}
		})
	}
}

// A write whose store call failed ends the run at its path, and nothing of a result beside the error is read: the
// concept is not counted in deprecated, whether the commit stood or it did not, and the reason says that the
// store's answer did not arrive — the dry run says where the concept stands. What stands after it is not written.
func TestDeprecateManyStopsAtAWriteWhoseAnswerDidNotArrive(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stands bool
	}{
		{"the commit stood and its answer was lost", true},
		{"the commit failed", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, writer, repo, f := newEditor(t)
			seedDeprecate(t, svc, writer, f.slug, 0)
			svc.repo = &deprecateRaceStore{Store: repo, loseAnswer: true, writeThrough: tc.stands}
			res, err := svc.DeprecateMany(t.Context(), writer, &Query{Bundle: f.slug, Tags: []string{"old"}}, true)
			require.NoError(t, err)
			require.NotNil(t, res.Stopped, "the run stops at the write")
			assert.Equal(t, "facts/beta", res.Stopped.Path, "the first path of the listing's order")
			assert.Equal(t, "put concept: "+errAnswerLost.Error()+"; the store's answer did not arrive; the dry run says where the concept stands", res.Stopped.Reason)
			assert.Equal(t, 0, res.Deprecated, "a result beside the error is nobody's to read")
			assert.Equal(t, []string{}, res.Paths)
			assert.Equal(t, 1, res.Already)
			after := mustGet(t, svc, writer, f.slug, "howto/run")
			assert.Equal(t, 1, after.Version, "what stands after the stopped path was not written")
			assert.Equal(t, okf.StatusStable, after.Status)
			// The dry run reads where the concept stands.
			svc.repo = repo
			dry, err := svc.DeprecateMany(t.Context(), writer, &Query{Bundle: f.slug, Tags: []string{"old"}}, false)
			require.NoError(t, err)
			beta := mustGet(t, svc, writer, f.slug, "facts/beta")
			if tc.stands {
				assert.Equal(t, 2, dry.Count, "the write the store committed")
				assert.Equal(t, "deprecated", beta.Status)
			} else {
				assert.Equal(t, 3, dry.Count, "the commit that failed wrote nothing")
				assert.Equal(t, okf.StatusStable, beta.Status)
			}
		})
	}
}

// The one-concept form's answer and errors change by nothing: a view that fails after the committed write answers
// the view's error in its words, the write standing; a store call that fails answers its error, and no result
// stands beside it.
func TestDeprecateConceptAnswersAsBefore(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	seedDeprecate(t, svc, writer, f.slug, 0)
	race := &deprecateRaceStore{Store: repo}
	svc.repo = race
	_, err := svc.DeprecateConcept(t.Context(), writer, f.slug, "facts/beta", "")
	assert.EqualError(t, err, "neighbors of facts/beta: the view's read broke")
	var unread *viewUnreadError
	assert.ErrorAs(t, err, &unread, "said apart: the store committed the write")
	beta := mustGet(t, svc, writer, f.slug, "facts/beta")
	assert.Equal(t, 2, beta.Version, "the write stands")
	assert.Equal(t, "deprecated", beta.Status)

	race.loseAnswer = true
	v, err := svc.DeprecateConcept(t.Context(), writer, f.slug, "facts/stale", "")
	assert.EqualError(t, err, "put concept: "+errAnswerLost.Error())
	assert.Nil(t, v)
	race.loseAnswer = true
	v, res, err := svc.deprecateConceptResult(t.Context(), writer, f.slug, "facts/stale", "")
	assert.EqualError(t, err, "put concept: "+errAnswerLost.Error())
	assert.Nil(t, v)
	assert.Equal(t, store.UpsertConceptResult{}, res, "no result beside the error")
}
