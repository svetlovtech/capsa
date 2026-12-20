package service

// The service is the Host (sdk.Host): the suite's checks 3–6 run over it on PostgreSQL, and its other offers are
// read here. No door calls it; a plugin's code does, given the service by the composition root.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
	"github.com/svetlovtech/capsa/sdk"
	"github.com/svetlovtech/capsa/sdk/sdctest"
)

// auditRows is the suite's reading of the store's audit log: the rows the feed shows, oldest first, with the
// token and the detail the row's data carries.
type auditRows struct {
	t  *testing.T
	db queryer
}

// queryer is what the fixture's database is to the reader.
type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (r auditRows) Rows() []sdctest.Row {
	rows, err := r.db.QueryContext(r.t.Context(), `SELECT action, bundle_id, path, data FROM audit_log WHERE changed ORDER BY seq`)
	require.NoError(r.t, err)
	defer rows.Close()
	var out []sdctest.Row
	for rows.Next() {
		var row sdctest.Row
		var bundleID, path *string
		// The row's data comes as its JSON: the driver hands bytes, and sql scans none into a struct.
		var raw json.RawMessage
		require.NoError(r.t, rows.Scan(&row.Action, &bundleID, &path, &raw))
		var data struct {
			Token  string          `json:"token"`
			Actor  string          `json:"actor"`
			Detail json.RawMessage `json:"detail"`
		}
		require.NoError(r.t, json.Unmarshal(raw, &data))
		require.NoError(r.t, json.Unmarshal(data.Detail, &row.Detail))
		row.TokenID, row.Actor = data.Token, data.Actor
		if bundleID != nil {
			row.BundleID = *bundleID
		}
		if path != nil {
			row.Path = *path
		}
		out = append(out, row)
	}
	require.NoError(r.t, rows.Err())
	return out
}

// taskRule is the core's leased type as the suite writes it: the rule tasks' code sets by its literal to-day.
var taskRule = sdk.TypeRule{Type: okf.TaskType, Statuses: []string{okf.TaskOpen, okf.TaskInProgress, okf.TaskDone}, Current: false, Leased: true}

// TestTheServiceIsTheHost runs the suite's checks over the real Host on PostgreSQL.
func TestTheServiceIsTheHost(t *testing.T) {
	f := newServiceFixture(t)
	log := &bytes.Buffer{}
	svc := New(f.repo, nil, slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), Config{})
	_, err := svc.CreateBundle(t.Context(), "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	b := f.base(t)
	sb := bundleOf(b)
	claim := func(tb testing.TB, path, holder string) {
		tb.Helper()
		_, err := svc.ClaimTask(tb.Context(), &store.Token{ID: holder, Name: "y", Scopes: []string{store.ScopeWrite}, AllBundles: true}, f.slug, path, "")
		require.NoError(tb, err)
	}
	sdctest.Run(t, sdctest.Checks{Host: svc, Log: auditRows{t: t, db: f.db}, Bundle: sb, Leased: taskRule, SeatLease: claim})
	sdctest.NoTextInLog(t, log.String())

	// The offers the checks do not read.
	ctx := t.Context()
	free := sdk.Caller{ID: "tok", Name: "tok", Scopes: []string{store.ScopeRead}}
	got, err := svc.BundleFor(ctx, free, f.slug)
	require.NoError(t, err)
	require.Equal(t, sb, got)
	_, err = svc.BundleFor(ctx, free, "no-such-bundle")
	require.ErrorIs(t, err, ErrNoBundle)
	restricted := sdk.Caller{Scopes: []string{store.ScopeRead}, BundleIDs: []string{"another"}}
	_, err = svc.BundleFor(ctx, restricted, f.slug)
	require.ErrorIs(t, err, ErrNoBundle, "a foreign bundle answers as an unknown one")
	require.Equal(t, []string{"another"}, svc.FilterFor(restricted).BundleIDs)
	handed := svc.FilterFor(restricted)
	handed.BundleIDs[0] = "changed" // a plugin changes the filter it was handed
	require.Equal(t, []string{"another"}, restricted.BundleIDs, "the filter handed to a plugin is a copy: the caller's restriction stays")
	require.Equal(t, []string{"another"}, svc.FilterFor(restricted).BundleIDs)
	require.Nil(t, svc.Embed(), "no provider is configured")
	require.NotPanics(t, func() { svc.Wake() })
	require.True(t, svc.Fit(sdk.WriteResult{}))
	require.False(t, svc.Fit(make([]byte, sdk.BudgetBytes)))
}

// Under the largest budget a configuration permits no size is over the budget, and a value that does not
// encode fits nothing all the same: the refusal is the encoding's own, never a size compared.
func TestFitRefusesWhatDoesNotEncodeUnderTheLargestBudget(t *testing.T) {
	svc := &Service{cfg: Config{MaxResultBytes: math.MaxInt}}
	require.False(t, svc.Fit(make(chan int)), "math.MaxInt is the measure of what does not encode, and still it fits nothing")
	require.True(t, svc.Fit(sdk.WriteResult{ID: 1, Version: 1}), "an answer that encodes stands under it")
}

// A plugin's write stands under the bundle's policy whatever lease rule it sets: AnyLeaseRefuses takes the
// janitor's rule, and the janitor's exemption from a read-only bundle is the janitor's own. The write is
// refused with the policy and nothing is written — no row, no concept.
func TestAPluginsWriteIntoAReadOnlyBundleIsRefused(t *testing.T) {
	svc, _, _ := readOnlySvc(t)
	b, err := svc.bundle(t.Context(), "kb")
	require.NoError(t, err)
	caller := sdk.Caller{ID: "tok-plugin", Name: "plugin", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	tok := tokenOf(&caller)
	head, err := svc.Changes(t.Context(), tok, nil, "kb", 0)
	require.NoError(t, err)
	for name, o := range map[string]sdk.WriteOptions{
		"under the janitor's rule, AnyLeaseRefuses": {AnyLeaseRefuses: true},
		"as any door's": {},
	} {
		_, err := svc.Put(t.Context(), caller, bundleOf(b), okf.Concept{ID: "notes/plugin", Content: playbookFile()}, o)
		require.ErrorIs(t, err, ErrReadOnly, name)
		require.ErrorIs(t, err, ErrForbidden, "%s: 403 on the admin API", name)
	}
	page, err := svc.Changes(t.Context(), tok, &head.Next, "kb", 0)
	require.NoError(t, err)
	require.Empty(t, page.Changes, "a refusal writes no row")
	_, err = svc.GetConcept(t.Context(), tok, "kb", "notes/plugin")
	require.ErrorIs(t, err, store.ErrNotFound, "nothing is stored")
}

// A plugin's write that is create-only and names a stored version disagrees with itself — a concept at that
// version is there, and create-only refuses one that is — and is refused before anything is written: no row,
// no concept. Each condition alone stands.
func TestAPluginsWriteNamesOneVersionsCondition(t *testing.T) {
	f := newServiceFixture(t)
	svc := New(f.repo, nil, slog.New(slog.DiscardHandler), Config{})
	_, err := svc.CreateBundle(t.Context(), "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	b := f.base(t)
	caller := sdk.Caller{ID: "tok-plugin", Name: "plugin", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	tok := tokenOf(&caller)
	head, err := svc.Changes(t.Context(), tok, nil, f.slug, 0)
	require.NoError(t, err)
	concept := okf.Concept{ID: "notes/plugin", Content: playbookFile()}

	_, err = svc.Put(t.Context(), caller, bundleOf(b), concept, sdk.WriteOptions{MustNotExist: true, ExpectedVersion: 1})
	require.ErrorIs(t, err, ErrInvalidVersion, "create-only against a stored version is refused")
	page, err := svc.Changes(t.Context(), tok, &head.Next, f.slug, 0)
	require.NoError(t, err)
	require.Empty(t, page.Changes, "a refusal writes no row")
	_, err = svc.GetConcept(t.Context(), tok, f.slug, concept.ID)
	require.ErrorIs(t, err, store.ErrNotFound, "nothing is stored")

	res, err := svc.Put(t.Context(), caller, bundleOf(b), concept, sdk.WriteOptions{MustNotExist: true})
	require.NoError(t, err, "create-only alone stands")
	require.True(t, res.Created)
	res, err = svc.Put(t.Context(), caller, bundleOf(b), concept, sdk.WriteOptions{ExpectedVersion: 1})
	require.NoError(t, err, "the expected version alone stands")
	require.False(t, res.Changed, "an unchanged write is a no-op")
}

// A plugin's write that exempts a holder and refuses every holder disagrees with itself, and is refused before
// anything is written — no row, no concept. Each rule alone stands.
func TestAPluginsWriteNamesOneLeaseRule(t *testing.T) {
	f := newServiceFixture(t)
	svc := New(f.repo, nil, slog.New(slog.DiscardHandler), Config{})
	_, err := svc.CreateBundle(t.Context(), "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	b := f.base(t)
	caller := sdk.Caller{ID: "tok-plugin", Name: "plugin", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	tok := tokenOf(&caller)
	head, err := svc.Changes(t.Context(), tok, nil, f.slug, 0)
	require.NoError(t, err)
	concept := okf.Concept{ID: "notes/plugin", Content: playbookFile()}

	_, err = svc.Put(t.Context(), caller, bundleOf(b), concept, sdk.WriteOptions{ExceptLeaseOf: caller.ID, AnyLeaseRefuses: true})
	require.ErrorIs(t, err, ErrLeaseRulesDisagree, "two lease rules are refused")
	page, err := svc.Changes(t.Context(), tok, &head.Next, f.slug, 0)
	require.NoError(t, err)
	require.Empty(t, page.Changes, "a refusal writes no row")
	_, err = svc.GetConcept(t.Context(), tok, f.slug, concept.ID)
	require.ErrorIs(t, err, store.ErrNotFound, "nothing is stored")

	res, err := svc.Put(t.Context(), caller, bundleOf(b), concept, sdk.WriteOptions{ExceptLeaseOf: caller.ID})
	require.NoError(t, err, "the holder's rule alone stands")
	require.True(t, res.Created)
	other := okf.Concept{ID: "notes/other", Content: playbookFile()}
	res, err = svc.Put(t.Context(), caller, bundleOf(b), other, sdk.WriteOptions{AnyLeaseRefuses: true})
	require.NoError(t, err, "the janitor's rule alone stands")
	require.True(t, res.Created)
}
