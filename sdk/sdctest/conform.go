package sdctest

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/okf"
	"github.com/svetlovtech/capsa/sdk"
)

// The text the suite writes into a concept's body. No log line and no audit row of a run carries it (checks 6 and 9).
const (
	BodyMarker = "sdctest-body-4d91e7"
)

// File is an OKF file of a type at a status: what the suite writes, and what a plugin's test may.
func File(typ, status, body string) string {
	return "---\ntype: " + typ + "\ntitle: sdctest probe\nstatus: " + status + "\n---\n" + body + "\n"
}

// Conform runs the suite's checks 2–6 and 9 for ext against a fake Host: what a plugin's own test
// runs (TestConforms). The plugin's rules are checked on their own, the fake is given them, and the
// Host is handed to a plugin that takes it after its construction (sdk.Hosted). The checks 1, 7 and 8
// are the registry's and the doors's: they read the registry and the doors, not the Host.
func Conform(t *testing.T, ext sdk.Extension) {
	t.Helper()
	rules := ext.Rules()
	Rules(t, rules, nil)
	leased := Probe
	for _, r := range rules {
		if r.Leased {
			leased = r
			break
		}
	}
	if !slices.ContainsFunc(rules, func(r sdk.TypeRule) bool { return r.Type == leased.Type }) {
		rules = append(slices.Clone(rules), Probe)
	}
	h := NewHost(rules)
	buf := &bytes.Buffer{}
	h.LogTo(buf)
	if hosted, ok := ext.(sdk.Hosted); ok {
		hosted.UseHost(h)
	}
	b := Bundles()[0]
	Run(t, Checks{Host: h, Log: h, Bundle: b, Leased: leased, Budget: h.Budget(), SeatLease: func(_ testing.TB, path, holder string) {
		h.Lease(b.ID, path, holder)
	}})
	NoTextInLog(t, buf.String())
}

// Rules is check 2: every rule names one type and its statuses; no rule of `rules` names a type twice,
// and none names one of `others` — the other plugins' rules; a leased rule names the statuses the lease
// stands over, which is every rule's.
func Rules(t *testing.T, rules, others []sdk.TypeRule) {
	t.Helper()
	seen := map[string]bool{}
	for _, r := range others {
		seen[r.Type] = true
	}
	for _, r := range rules {
		require.NotEmpty(t, r.Type, "a rule names one type")
		require.NotEmpty(t, r.Statuses, "the rule of %s names its statuses", r.Type)
		require.False(t, seen[r.Type], "two plugins bring the type %s", r.Type)
		seen[r.Type] = true
	}
}

// Checks is one run of the suite's checks 3–6 over any Host: the fake's own run, or the core's over
// its service. The writes go to Bundle as the type Leased names — the leased type is where the lease
// rule stands — and SeatLease seats a lease on a path for a token, as a claim does in the core. A
// Budget of zero is the contract's own.
type Checks struct {
	Host      sdk.Host
	Log       AuditLog
	Bundle    sdk.Bundle
	Leased    sdk.TypeRule
	Budget    int
	SeatLease func(t testing.TB, path, holder string)
}

// Run is the checks 3–6 over a Host: the write, the restriction, the budget and the audit.
func Run(t *testing.T, c Checks) { //nolint:gocritic // a run is one literal a test writes; it is read, never mutated
	t.Helper()
	require.NotNil(t, c.Host)
	require.NotNil(t, c.Log)
	require.NotEmpty(t, c.Leased.Type)
	require.NotNil(t, c.SeatLease, "the run seats a lease: the third refusal of a write is checked")
	c.write(t)
	c.restriction(t)
	c.budget(t)
	c.audit(t)
}

// write is check 3 against the Host.
func (c *Checks) write(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	b, typ := c.Bundle, c.Leased.Type
	status := "open"
	if len(c.Leased.Statuses) > 0 {
		status = c.Leased.Statuses[0]
	}
	x := sdk.Caller{ID: "tok-x", Name: "x", Scopes: []string{"read", "write"}}
	y := sdk.Caller{ID: "tok-y", Name: "y", Scopes: []string{"read", "write"}}
	foreign := sdk.Caller{ID: "tok-f", Name: "f", Scopes: []string{"write"}, BundleIDs: []string{"not-" + b.ID}}
	path, other := "probe/one", "probe/two"
	first := okf.Concept{ID: path, Type: typ, Content: File(typ, status, "the first body "+BodyMarker)}
	second := okf.Concept{ID: path, Type: typ, Content: File(typ, status, "the second body "+BodyMarker)}

	// One write: the concept and one audit row, the row the request's last entry.
	before := len(c.Log.Rows())
	res, err := c.Host.Put(ctx, x, b, first, sdk.WriteOptions{MustNotExist: true, Audit: &sdk.AuditRow{Action: "probe.create", Extra: sdk.Detail{"n": 1}}})
	require.NoError(t, err)
	require.True(t, res.Created)
	require.True(t, res.Changed)
	require.Equal(t, 1, res.Version)
	rows := c.Log.Rows()
	require.Len(t, rows, before+1, "one write is one audit row")
	c.isRow(t, &rows[len(rows)-1], &x, "probe.create", path, sdk.Detail{"n": 1})
	if h, ok := c.Log.(*Host); ok {
		require.Equal(t, []string{"concept " + path + " v1", "row probe.create"}, h.events[len(h.events)-2:], "the audit row is the request's last entry")
	}

	// A retried write of the unchanged content is a no-op.
	res, err = c.Host.Put(ctx, x, b, first, sdk.WriteOptions{ExpectedVersion: 1, Audit: &sdk.AuditRow{Action: "probe.create"}})
	require.NoError(t, err)
	require.False(t, res.Changed)
	require.Equal(t, 1, res.Version)
	require.Len(t, c.Log.Rows(), before+1, "an unchanged write is no row of the feed")

	// A foreign bundle and a wrong expected version write none: the next write lands where the refusals left.
	stood := len(c.Log.Rows())
	_, err = c.Host.Put(ctx, foreign, b, okf.Concept{ID: other, Type: typ, Content: File(typ, status, "nowhere")}, sdk.WriteOptions{})
	require.Error(t, err)
	_, err = c.Host.Put(ctx, x, b, second, sdk.WriteOptions{ExpectedVersion: 7})
	require.Error(t, err)
	require.Len(t, c.Log.Rows(), stood, "a refused write writes no row")
	res, err = c.Host.Put(ctx, x, b, second, sdk.WriteOptions{ExpectedVersion: 1})
	require.NoError(t, err)
	require.Equal(t, 2, res.Version, "nothing of the refused writes was stored")

	// A retry of that write is a no-op: the content is the stored one and the concept passed the version
	// the caller read. A version it never reached is refused whatever the content, and so is create-only
	// against a stored concept.
	res, err = c.Host.Put(ctx, x, b, second, sdk.WriteOptions{ExpectedVersion: 1})
	require.NoError(t, err, "an unchanged retry from an earlier version is a no-op")
	require.False(t, res.Changed)
	require.Equal(t, 2, res.Version)
	_, err = c.Host.Put(ctx, x, b, second, sdk.WriteOptions{ExpectedVersion: 7})
	require.Error(t, err, "a version the concept never reached is refused, whatever the content")
	_, err = c.Host.Put(ctx, x, b, second, sdk.WriteOptions{MustNotExist: true})
	require.Error(t, err, "create-only against a stored concept is refused")
	// Two options that disagree are refused before the content is read, on a no-op no less than on a change.
	_, err = c.Host.Put(ctx, x, b, second, sdk.WriteOptions{ExpectedVersion: 1, ExceptLeaseOf: x.ID, AnyLeaseRefuses: true})
	require.Error(t, err, "ExceptLeaseOf with AnyLeaseRefuses is refused, whatever the content")
	_, err = c.Host.Put(ctx, x, b, second, sdk.WriteOptions{MustNotExist: true, ExpectedVersion: 2})
	require.Error(t, err, "create-only with an expected version is refused, whatever the content")
	require.Len(t, c.Log.Rows(), stood+1, "a no-op and the refusals write no row")

	// A live lease of another caller writes none: the rule is the type's, named by the caller or not.
	third := okf.Concept{ID: path, Type: typ, Content: File(typ, status, "the third body "+BodyMarker)}
	c.SeatLease(t, path, y.ID)
	stood = len(c.Log.Rows())
	for _, o := range []sdk.WriteOptions{{}, {ExceptLeaseOf: x.ID}, {AnyLeaseRefuses: true}} {
		_, err = c.Host.Put(ctx, x, b, third, o)
		require.Error(t, err, "a lease of another token refuses the write")
	}
	// A leased concept replaced by a type that is not leased is a change of it all the same: the stored
	// type keeps its rule, and another caller's lease refuses the write.
	_, err = c.Host.Put(ctx, x, b, okf.Concept{ID: path, Type: "Note", Content: File("Note", "stable", "a note in its place "+BodyMarker)}, sdk.WriteOptions{})
	require.Error(t, err, "a leased concept replaced by another type is refused under another caller's lease")
	require.Len(t, c.Log.Rows(), stood, "a refused write writes no row")
	res, err = c.Host.Put(ctx, y, b, third, sdk.WriteOptions{ExceptLeaseOf: y.ID, Audit: &sdk.AuditRow{Action: "probe.transition"}})
	require.NoError(t, err, "the holder's own write lands")
	require.True(t, res.Changed, "and it is the first write of what the refusals carried")
	rows = c.Log.Rows()
	require.Len(t, rows, stood+1)
	c.isRow(t, &rows[len(rows)-1], &y, "probe.transition", path, nil)
	again, err := c.Host.Put(ctx, y, b, third, sdk.WriteOptions{ExceptLeaseOf: y.ID, ExpectedVersion: res.Version})
	require.NoError(t, err)
	require.False(t, again.Changed)
	require.Equal(t, res.Version, again.Version)

	res, err = c.Host.Put(ctx, x, b, okf.Concept{ID: other, Type: typ, Content: File(typ, status, "nowhere")}, sdk.WriteOptions{MustNotExist: true})
	require.NoError(t, err, "the bundle that refused the foreign caller's write holds nothing of it")
	require.True(t, res.Created)

	// The type is the file's as the production parser reads it — a comment beside the key leaves it the
	// leased type —, so a file written so is refused under another caller's lease like any other.
	commented := "---\ntype: " + typ + " # the type, a comment beside it\nstatus: " + status + "\n---\nthe fourth body " + BodyMarker + "\n"
	c.SeatLease(t, other, y.ID)
	stood = len(c.Log.Rows())
	_, err = c.Host.Put(ctx, x, b, okf.Concept{ID: other, Type: typ, Content: commented}, sdk.WriteOptions{})
	require.Error(t, err, "a leased type read from the file is refused under another caller's lease")
	require.Len(t, c.Log.Rows(), stood, "a refused write writes no row")
}

// isRow reads one audit row: the caller's token and actor, the action, the bundle and the path, and a
// detail that carries what was named among what the core adds — identifiers, never a concept's text.
func (c *Checks) isRow(t *testing.T, row *Row, by *sdk.Caller, action, path string, want sdk.Detail) {
	t.Helper()
	require.Equal(t, by.ID, row.TokenID)
	require.Equal(t, by.Name, row.Actor)
	require.Equal(t, action, row.Action)
	require.Equal(t, c.Bundle.ID, row.BundleID)
	require.Equal(t, path, row.Path)
	require.NotContains(t, jsonOf(t, row.Detail), BodyMarker, "no text of a concept reaches a row")
	for k, v := range want {
		require.Contains(t, row.Detail, k)
		require.Equal(t, jsonOf(t, v), jsonOf(t, row.Detail[k]), "the detail's %s", k)
	}
}

// restriction is check 4: a foreign bundle answers as an unknown one, and the filter is the caller's.
func (c *Checks) restriction(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	foreign := sdk.Caller{ID: "tok-f", Name: "f", Scopes: []string{"read"}, BundleIDs: []string{"not-" + c.Bundle.ID}}
	_, errForeign := c.Host.BundleFor(ctx, foreign, c.Bundle.Slug)
	const unknown = "no-such-bundle"
	_, errUnknown := c.Host.BundleFor(ctx, foreign, unknown)
	require.Error(t, errForeign)
	require.Error(t, errUnknown)
	require.Equal(t, strings.ReplaceAll(errForeign.Error(), c.Bundle.Slug, ""), strings.ReplaceAll(errUnknown.Error(), unknown, ""),
		"a foreign bundle and an unknown one answer alike")

	free := sdk.Caller{ID: "tok-free", Name: "free", Scopes: []string{"read"}}
	for _, caller := range []sdk.Caller{free, foreign} {
		// The restriction is kept apart from every slice the Host may hand back: the caller's own is
		// compared with it after the filter was changed, in place, and so is the next ask's.
		want := slices.Clone(caller.BundleIDs)
		f := c.Host.FilterFor(caller)
		require.ElementsMatch(t, want, f.BundleIDs, "BundleIDs are the token's alone")
		if len(f.BundleIDs) > 0 {
			f.BundleIDs[0] = c.Bundle.ID // an element of the filter it was handed, in place: whatever a plugin asks of it
		}
		require.Equal(t, want, caller.BundleIDs, "the caller's restriction stays the caller's")
		f2 := c.Host.FilterFor(caller)
		require.ElementsMatch(t, want, f2.BundleIDs, "the next ask is the token's again: never widened")
	}
}

// budget is check 5: Fit says yes under the byte budget and no over it — the measure is the JSON.
func (c *Checks) budget(t *testing.T) {
	t.Helper()
	budget := c.Budget
	if budget <= 2 {
		budget = sdk.BudgetBytes
	}
	require.True(t, c.Host.Fit(sdk.WriteResult{ID: 1, Version: 1}), "a small answer stands under the budget")
	require.Equal(t, budget, sdk.JSONBytes(strings.Repeat("a", budget-2)), "the measure is the JSON encoding")
	require.True(t, c.Host.Fit(strings.Repeat("a", budget-2)))
	require.False(t, c.Host.Fit(strings.Repeat("a", budget-1)), "an answer over the budget is not returned whole")
	require.False(t, c.Host.Fit(make(chan int)), "an answer that does not encode fits nothing, whatever the budget")
}

// audit is check 6: the best-effort row carries the identifiers given and the caller's own — no text.
func (c *Checks) audit(t *testing.T) {
	t.Helper()
	by := sdk.Caller{ID: "tok-a", Name: "a", Scopes: []string{"write"}}
	want := sdk.Detail{"count": 3, "path_kind": "probe"}
	before := len(c.Log.Rows())
	c.Host.Audit(t.Context(), by, "probe.run", c.Bundle.ID, "probe/one", want)
	rows := c.Log.Rows()
	require.Len(t, rows, before+1, "one call is one row")
	c.isRow(t, &rows[len(rows)-1], &by, "probe.run", "probe/one", want)
	require.JSONEq(t, jsonOf(t, want), jsonOf(t, rows[len(rows)-1].Detail), "the row carries the identifiers given, and the core adds none")
}

// NoTextInLog is check 9: no log line of a run carries a text the suite wrote.
func NoTextInLog(t *testing.T, log string) {
	t.Helper()
	if text, found := textInLog(log); found {
		require.Fail(t, "a log line carries a text the suite wrote", "the text: %s", text)
	}
}

// textInLog is the first of the suite's texts a log line carries, and whether one does.
func textInLog(log string) (string, bool) {
	for _, text := range []string{BodyMarker, "the first body", "the second body", "nowhere"} {
		if strings.Contains(log, text) {
			return text, true
		}
	}
	return "", false
}

// jsonOf is v as the JSON a row carries: the one measure of a detail on both sides of the contract.
func jsonOf(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v) //nolint:errchkjson // a detail is identifiers; one that does not encode fails the assertion below
	require.NoError(t, err)
	return string(raw)
}
