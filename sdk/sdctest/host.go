// Package sdctest is the conformance suite of the plugin contract
// (docs/plugins-contract.md §3): a fake Host and a fake Extension. A plugin's
// own test runs Conform against the fake Host; the core's test runs the
// checks over any Host — its own service — through Checks. The fake is a
// model of the contract, not of the service: every invariant the comments of
// sdk.Host name is kept here, and nothing of the core's beyond them.
package sdctest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"sync"

	"github.com/svetlovtech/capsa/okf"
	"github.com/svetlovtech/capsa/sdk"
)

// ErrRefused is the fake's refusal of a write. The contract says that a
// refused write writes no row; the kind of its error is the core's.
var ErrRefused = errors.New("sdctest: the write is refused")

// ErrNoBundle is what the fake answers for an unknown bundle and for a
// foreign one — alike, as the contract asks.
var ErrNoBundle = errors.New("sdctest: no such bundle")

// Row is an audit row as the suite reads one: identifiers only.
type Row struct {
	TokenID  string
	Actor    string
	Action   string
	BundleID string
	Path     string
	Detail   sdk.Detail
}

// AuditLog is how the suite reads the rows a Host wrote: the fake Host is
// one, and a test of another Host adapts its store's rows to it. Rows answers
// them in the order they were written.
type AuditLog interface {
	Rows() []Row
}

// Host is the fake Host: bundles, concepts with their versions, the leases
// the leased types carry and the audit rows, under a byte budget. A write is
// one step — the concept and its row — or none of it, and the row is that
// step's last entry.
type Host struct {
	mu       sync.Mutex
	bundles  map[string]sdk.Bundle
	concepts map[string]*entry
	leases   map[string]string
	rules    []sdk.TypeRule
	rows     []Row
	events   []string
	seq      int64
	budget   int
	embedder sdk.Embedder
	logger   *slog.Logger
	wakes    int
}

type entry struct {
	id      int64
	version int
	content string
	typ     string // the type the stored file names: the lease rule stands over it whatever replaces it
}

// Bundles answers the two bundles the suite works with.
func Bundles() []sdk.Bundle {
	return []sdk.Bundle{
		{ID: "b-one", Slug: "one", Title: "One", OKFVersion: "0.3"},
		{ID: "b-two", Slug: "two", Title: "Two", OKFVersion: "0.3"},
	}
}

// NewHost makes a fake Host over the bundles (the suite's two when none is
// named) that knows the type rules: a write of a type whose rule is Leased
// takes the lease rule.
func NewHost(rules []sdk.TypeRule, bundles ...sdk.Bundle) *Host {
	if len(bundles) == 0 {
		bundles = Bundles()
	}
	h := &Host{bundles: map[string]sdk.Bundle{}, concepts: map[string]*entry{}, leases: map[string]string{},
		rules: slices.Clone(rules), budget: sdk.BudgetBytes, logger: slog.New(slog.DiscardHandler)}
	for i := range bundles {
		h.bundles[bundles[i].Slug] = bundles[i]
	}
	return h
}

// LogTo logs every call to w. The fake's diagnostics are at debug, so the handler reads that level: at
// the default an empty log would stand, whatever a line carried. Identifiers alone.
func (h *Host) LogTo(w io.Writer) {
	h.logger = slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// SetEmbedder is the provider Embed answers.
func (h *Host) SetEmbedder(e sdk.Embedder) { h.embedder = e }

// Lease seats a lease on a concept for a token: what a claim does in the
// core, through a door of its own — never Put.
func (h *Host) Lease(bundleID, path, tokenID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.leases[bundleID+"/"+path] = tokenID
}

// Rows answers the audit rows in the order they were written.
func (h *Host) Rows() []Row {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.rows)
}

// Wakes is how many times Wake was called.
func (h *Host) Wakes() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.wakes
}

// Budget is the fake's byte budget.
func (h *Host) Budget() int { return h.budget }

// Put is the one write: the bundle is read again by its slug under the
// caller's restriction, the conditions are the caller's, the lease rule the
// type's, and a refused or unchanged write writes nothing.
func (h *Host) Put(_ context.Context, c sdk.Caller, b sdk.Bundle, concept okf.Concept, o sdk.WriteOptions) (sdk.WriteResult, error) { //nolint:gocritic // the contract's signature (sdk.Host): a caller and a bundle by value
	h.mu.Lock()
	defer h.mu.Unlock()
	h.log("put", "bundle", b.Slug, "path", concept.ID)
	return h.write(c, b, concept, o)
}

func (h *Host) write(c sdk.Caller, b sdk.Bundle, in okf.Concept, o sdk.WriteOptions) (sdk.WriteResult, error) { //nolint:gocritic // the contract's signature (sdk.Host): a caller and a bundle by value
	stored, known := h.bundles[b.Slug]
	if !known || stored.ID != b.ID || !allows(&c, stored.ID) {
		return sdk.WriteResult{}, fmt.Errorf("%w: %s", ErrNoBundle, b.Slug)
	}
	// The write scope is asked before anything changes, as the service asks it: a caller under read
	// alone writes nothing — no concept, no row.
	if !mayWrite(&c) {
		return sdk.WriteResult{}, fmt.Errorf("%w: the write scope", ErrRefused)
	}
	// Two options that disagree are refused before anything is read, a no-op no less than a change, as the
	// service refuses them before the content: create-only against an expected version; ExceptLeaseOf, which
	// exempts one holder, with AnyLeaseRefuses, which refuses whoever holds.
	if o.MustNotExist && o.ExpectedVersion > 0 {
		return sdk.WriteResult{}, fmt.Errorf("%w: create-only with the expected version %d; the two conditions disagree", ErrRefused, o.ExpectedVersion)
	}
	if o.ExceptLeaseOf != "" && o.AnyLeaseRefuses {
		return sdk.WriteResult{}, fmt.Errorf("%w: ExceptLeaseOf %q and AnyLeaseRefuses", ErrRefused, o.ExceptLeaseOf)
	}
	key := stored.ID + "/" + in.ID
	cur := h.concepts[key]
	if o.ExpectedVersion < 0 || (o.MustNotExist && cur != nil) {
		return sdk.WriteResult{}, fmt.Errorf("%w: the version", ErrRefused)
	}
	// A write of the stored content is a no-op, and a retry from an earlier version no less: the concept
	// passed the version the caller read. A version it never reached is refused, whatever the content.
	unchanged := cur != nil && cur.content == in.Content
	if o.ExpectedVersion > 0 && (cur == nil || cur.version != o.ExpectedVersion) && (!unchanged || cur.version <= o.ExpectedVersion) {
		return sdk.WriteResult{}, fmt.Errorf("%w: the version", ErrRefused)
	}
	if unchanged {
		return sdk.WriteResult{ID: cur.id, Version: cur.version}, nil
	}
	typ := ""
	rule := sdk.TypeRule{}
	if p, err := okf.ParseConcept(in.ID, "", []byte(in.Content)); err == nil {
		typ, rule = p.Type, h.ruleOf(p.Type) // the file's type as the production parser reads it: a comment beside it, a quoted key
	}
	if cur != nil && h.ruleOf(cur.typ).Leased {
		rule = h.ruleOf(cur.typ) // a leased type replaced by another is a change of a leased concept, as the core's write reads it
	}
	except, refuseAny := o.ExceptLeaseOf, o.AnyLeaseRefuses
	if rule.Leased && except == "" && !refuseAny {
		if c.ID == "" {
			refuseAny = true
		} else {
			except = c.ID
		}
	}
	holder, held := h.leases[key]
	if held && (refuseAny || (except != "" && holder != except)) {
		return sdk.WriteResult{}, fmt.Errorf("%w: a lease of another token", ErrRefused)
	}
	h.seq++
	out := sdk.WriteResult{ID: h.seq, Changed: true, Version: 1, Created: cur == nil}
	if cur != nil {
		out.ID, out.Version = cur.id, cur.version+1
	}
	h.concepts[key] = &entry{id: out.ID, version: out.Version, content: in.Content, typ: typ}
	h.events = append(h.events, fmt.Sprintf("concept %s v%d", in.ID, out.Version))
	action := "concept.put"
	if o.Audit != nil && o.Audit.Action != "" {
		action = o.Audit.Action
	}
	var extra sdk.Detail
	if o.Audit != nil {
		extra = o.Audit.Extra
	}
	h.rows = append(h.rows, Row{TokenID: c.ID, Actor: c.Name, Action: action, BundleID: stored.ID, Path: in.ID, Detail: maps.Clone(extra)})
	h.events = append(h.events, "row "+action)
	if held && holder != "" && holder == o.ExceptLeaseOf {
		delete(h.leases, key) // the holder's transition ends the lease
	}
	return out, nil
}

// BundleFor answers the bundle a slug names under the caller's restriction.
func (h *Host) BundleFor(_ context.Context, c sdk.Caller, slug string) (sdk.Bundle, error) { //nolint:gocritic // the contract's signature (sdk.Host): a caller and a bundle by value
	h.mu.Lock()
	defer h.mu.Unlock()
	h.log("bundle-for", "bundle", slug)
	b, known := h.bundles[slug]
	if !known || !allows(&c, b.ID) {
		return sdk.Bundle{}, fmt.Errorf("%w: %s", ErrNoBundle, slug)
	}
	return b, nil
}

// FilterFor is a filter that restricts to the caller's bundles and to nothing else.
func (h *Host) FilterFor(c sdk.Caller) sdk.Filter { //nolint:gocritic // the contract's signature (sdk.Host): a caller and a bundle by value
	return sdk.Filter{BundleIDs: slices.Clone(c.BundleIDs)}
}

// Audit appends the one best-effort row: the identifiers given, the token and the actor the caller's.
func (h *Host) Audit(_ context.Context, c sdk.Caller, action, bundleID, path string, detail sdk.Detail) { //nolint:gocritic // the contract's signature (sdk.Host): a caller and a bundle by value
	h.mu.Lock()
	defer h.mu.Unlock()
	h.log("audit", "action", action, "bundle", bundleID, "path", path)
	h.rows = append(h.rows, Row{TokenID: c.ID, Actor: c.Name, Action: action, BundleID: bundleID, Path: path, Detail: maps.Clone(detail)})
}

// Embed is the provider set (SetEmbedder); nil when none is.
func (h *Host) Embed() sdk.Embedder { return h.embedder }

// Wake counts the call.
func (h *Host) Wake() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.wakes++
}

// Fit says whether v stands under the fake's byte budget: a value that does not encode fits nothing,
// whatever the budget.
func (h *Host) Fit(v any) bool { return sdk.FitsBudget(v, h.budget) }

func (h *Host) log(msg string, kv ...any) { h.logger.Debug(msg, kv...) }

// allows says whether the caller may name the bundle: an unrestricted caller may name every one.
func allows(c *sdk.Caller, bundleID string) bool {
	return len(c.BundleIDs) == 0 || slices.Contains(c.BundleIDs, bundleID)
}

// mayWrite says whether the caller's scopes let it write: write or admin.
func mayWrite(c *sdk.Caller) bool {
	return slices.Contains(c.Scopes, "write") || slices.Contains(c.Scopes, "admin")
}

// ruleOf is the type rule of a type the rules name; the zero rule for one they do not.
func (h *Host) ruleOf(typ string) sdk.TypeRule {
	for _, r := range h.rules {
		if r.Type == typ {
			return r
		}
	}
	return sdk.TypeRule{}
}

// Extension is a plugin written as the contract asks: Extension and Hosted,
// one type — leased — and nothing else.
type Extension struct {
	host sdk.Host
}

var (
	_ sdk.Extension = (*Extension)(nil)
	_ sdk.Hosted    = (*Extension)(nil)
)

// Probe is the type the fake extension brings: leased, and not current knowledge.
var Probe = sdk.TypeRule{Type: "Probe", Statuses: []string{"open", "done"}, Current: false, Leased: true}

// Rules are the fake's one rule.
func (*Extension) Rules() []sdk.TypeRule { return []sdk.TypeRule{Probe} }

// UseHost takes the Host the composition root hands it.
func (e *Extension) UseHost(h sdk.Host) { e.host = h }

// Create writes a concept of its type through the Host, as a plugin does: the
// lease rule is the type's and the row its own.
func (e *Extension) Create(ctx context.Context, c sdk.Caller, b sdk.Bundle, path, body string) (sdk.WriteResult, error) { //nolint:gocritic // the contract's signature (sdk.Host): a caller and a bundle by value
	return e.host.Put(ctx, c, b, okf.Concept{ID: path, Type: Probe.Type, Content: File(Probe.Type, "open", body)}, //nolint:wrapcheck // the Host's error as a plugin's test reads it
		sdk.WriteOptions{Audit: &sdk.AuditRow{Action: "probe.create", Extra: sdk.Detail{"n": 1}}})
}
