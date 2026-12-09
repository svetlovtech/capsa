package store

// Proposals: a change an agent asks a person to publish. A proposal is a node
// of the installation's state, as an episode and an audit row are, and never
// OKF: it is no `Concept` — `draft` and `stable` are both searched — and no
// search, listing or export reaches its label. It hangs under its bundle by
// HAS_PROPOSAL, so a bundle's delete drops it.
//
// Two requests write a proposal and nothing else does: the insert, and the
// guarded decision — `state == pending` is its lane, so a request sent again
// finds the proposal decided, answers, and writes nothing. The audit row is
// the last entry of each, under its lane (doc.go, rule 3). A target that moved
// is not a state of the node: the service sees it at a read, from the target's
// version, and no request sets a state for it.
//
// The page's order is the node's own id, `nid`, set by the entry after the
// create — as a task note's and the query log's is: no counter, no hot node.
// Every page filters on `bundle_id` and asks one bound (doc.go, rules 1 and
// 2). Which bundles a caller may read is the service's (`visible`): the store
// is given one bundle's id and never learns of a bundle the caller may not
// read.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The states of a proposal. A target that moved is not one of them.
const (
	ProposalPending   = "pending"
	ProposalPublished = "published"
	ProposalRefused   = "refused"
)

// The two audit actions of a proposal. The detail of each holds identifiers
// only.
const (
	ActionProposalCreate = "proposal.create"
	ActionProposalDecide = "proposal.decide"
)

// ErrInvalidProposalDecision marks a decision that is neither of the two
// words, refused before anything is sent.
var ErrInvalidProposalDecision = errors.New("capsa: invalid proposal decision")

// ProposalPage is how many proposals one page reads when the caller names no
// limit.
const ProposalPage = 50

// proposalColumns are what a page's row carries: no content — a list is read
// often and a diff is read one at a time (ProposalByID).
var proposalColumns = []string{"nid", "bundle", "bundle_id", propPath, "actor", "token_id", "created_at",
	"expected_version", "episodes", "state", "decided_at", "decided_by"}

// proposalProps are what the point read asks: the columns and the content.
var proposalProps = append(slices.Clone(proposalColumns), propContent, "op")

// ProposalDraft is what an insert stores.
type ProposalDraft struct {
	// Path is the target: the concept the change is made to.
	Path string
	// ExpectedVersion is the version the change was made against; 0 a new
	// concept.
	ExpectedVersion int64
	// Episodes are the source episodes' ids.
	Episodes []int64
	// Content is the file as a put would write it.
	Content string
	// Op is an edit's Edit as JSON; empty for a whole file.
	Op string
	// TokenID and Actor are who proposed, as an audit row names them.
	TokenID string
	Actor   string
}

// Proposal is one change that waits for a word, or had one.
type Proposal struct {
	// ID is the node's own id: the page's order, newest last — and the
	// handle a decision names.
	ID        int64     `json:"id"`
	Bundle    string    `json:"bundle"`
	BundleID  string    `json:"bundle_id"`
	Path      string    `json:"path"`
	Actor     string    `json:"actor"`
	TokenID   string    `json:"token_id"`
	CreatedAt time.Time `json:"created_at"`
	// ExpectedVersion is the version the change was made against; 0 a new
	// concept.
	ExpectedVersion int64   `json:"expected_version"`
	Episodes        []int64 `json:"episodes"`
	// State is pending, published or refused.
	State string `json:"state"`
	// DecidedAt and DecidedBy are absent until a decision.
	DecidedAt *time.Time `json:"decided_at,omitempty"`
	DecidedBy string     `json:"decided_by,omitempty"`
	// Content and Op are read by ProposalByID alone: a page carries neither.
	Content string `json:"content,omitempty"`
	Op      string `json:"op,omitempty"`
}

// CreateProposal stores a proposal of the bundle bundleID, pending, and
// records its row in the same request: the node behind a HAS_PROPOSAL edge,
// its nid, the audit row last under the same lane. It answers the node's id.
// An unknown bundle is ErrNotFound and nothing is written. The row's detail
// holds the expected version and the count of the episodes — identifiers and
// a count; the path is the row's own. The proposal's id is not in it: a node
// knows its own id only inside its request, and the row's detail is a string
// made before it.
func (r *Repo) CreateProposal(ctx context.Context, bundleID string, d *ProposalDraft, audit AuditRow) (int64, error) {
	const op = "create proposal"
	if d == nil || d.Path == "" || d.ExpectedVersion < 0 {
		return 0, fmt.Errorf("%s: a proposal names a path and a version of 0 or more", op)
	}
	slug, err := r.bundleSlug(ctx, bundleID)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}
	w := newWrite("create_proposal")
	w.Lookup("b", helixdb.LabelBundle, "id", w.Str("bundle", bundleID))
	props := helix.Props{
		helix.Prop("bundle", w.Str("slug", slug)), helix.Prop("bundle_id", w.Str("bundle_id", bundleID)),
		helix.Prop(propPath, w.Str(propPath, d.Path)),
		helix.Prop("actor", w.Str("actor", d.Actor)), helix.Prop("token_id", w.Str("token_id", d.TokenID)),
		helix.Prop("created_at", helix.ExprTimestamp()),
		helix.Prop("expected_version", w.I64("expected_version", d.ExpectedVersion)),
		helix.Prop("episodes", w.I64s("episodes", d.Episodes)),
		helix.Prop(propContent, w.Str(propContent, d.Content)),
		helix.Prop("state", w.Str("state", ProposalPending)),
	}
	// An optional property is an absent one, never an empty string.
	if d.Op != "" {
		props = append(props, helix.Prop("op", w.Str("op", d.Op)))
	}
	w.When("p", "b", helix.G().N(helix.NodeVar("b")).AddN(helixdb.LabelProposal, props))
	w.Edge("e", "p", "b", helixdb.EdgeHasProposal, "p", nil)
	// The node's own id is the page's order: the entry after the create sets
	// it (ExprID() inside the add_n is not it).
	w.When("nid", "p", helix.G().N(helix.NodeVar("p")).SetProperty("nid", helix.ExprID()))
	w.Project("got", "p", propID, "nid")
	// The row's action is the store's to name, whatever the caller passed.
	audit.Action = ActionProposalCreate
	w.CounterIf("p", helixdb.AuditCounter)
	w.AuditIf("p", audit, &Bundle{ID: bundleID, Slug: slug}, d.Path,
		map[string]any{"expected_version": d.ExpectedVersion, "episodes": len(d.Episodes)})
	ans, err := r.Send(ctx, w)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}
	row, found, err := ans.Row("got")
	if err != nil {
		return 0, fmt.Errorf("%s: the proposal did not come back: %w", op, err)
	}
	if !found {
		// The bundle was there at the read and is gone at the write: its
		// lane is empty, and so is everything under it.
		return 0, fmt.Errorf("%w: bundle %s", ErrNotFound, bundleID)
	}
	if id := row.ID(); row.Err() == nil && id > 0 {
		return id, nil
	}
	return 0, fmt.Errorf("%s: the proposal's id: %w", op, row.Err())
}

// ProposalByID reads one proposal — the preview's read: everything a page
// carries and its content and op. found is false when no node has the id, or
// the node is not a proposal's. Which bundles the caller may read is the
// service's: it reads BundleID from the row.
func (r *Repo) ProposalByID(ctx context.Context, id int64) (p *Proposal, found bool, err error) {
	const op = "proposal by id"
	row, found, err := r.OneByID(ctx, id, proposalProps...)
	if err != nil || !found {
		return nil, false, opErr(op, err)
	}
	if !row.Has("state") {
		return nil, false, nil
	}
	if err := row.Err(); err != nil {
		return nil, false, fmt.Errorf("%s: %w", op, err)
	}
	p = new(Proposal)
	*p = proposalOf(row)
	p.Content, p.Op = row.Str(propContent), row.Str("op")
	return p, true, nil
}

// ListProposals reads a page of the bundle's proposals oldest first, in the
// state given ("" — every state): the nodes whose nid is greater than after —
// 0 is the first — down to limit rows (ProposalPage when limit is not
// positive). The next page starts at the last row's ID. A row of another
// bundle is never on it: the filter is bundle_id.
func (r *Repo) ListProposals(ctx context.Context, bundleID, state string, after int64, limit int) ([]Proposal, error) {
	return r.proposals(ctx, NewPage(helixdb.LabelProposal).After("nid", after).Asc("nid"), bundleID, state, limit)
}

// RecentProposals reads a page of the bundle's proposals newest first, in the
// state given: the nodes whose nid is less than before — 0 is the head — down
// to limit rows, as ListProposals cuts it. One bound, the upper one here
// (doc.go, rule 1). The next page starts at the last row's ID.
func (r *Repo) RecentProposals(ctx context.Context, bundleID, state string, before int64, limit int) ([]Proposal, error) {
	p := NewPage(helixdb.LabelProposal)
	if before > 0 {
		p = p.Before("nid", before)
	} else {
		p = p.After("nid", 0)
	}
	return r.proposals(ctx, p.Desc("nid"), bundleID, state, limit)
}

// proposals sends a page of one bundle: one bound and the bundle's filter.
func (r *Repo) proposals(ctx context.Context, p *Page, bundleID, state string, limit int) ([]Proposal, error) {
	const op = "list proposals"
	if limit <= 0 {
		limit = ProposalPage
	}
	p.Eq("bundle_id", bundleID)
	if state != "" {
		p.Eq("state", state)
	}
	rows, err := r.Rows(ctx, p.Limit(limit).Props(proposalColumns...))
	if err != nil {
		return nil, opErr(op, err)
	}
	out := make([]Proposal, len(rows))
	for i := range rows {
		out[i] = proposalOf(&rows[i])
		if err := rows[i].Err(); err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
	}
	return out, nil
}

// proposalOf is a row of proposalColumns as a proposal.
func proposalOf(row *Row) Proposal {
	p := Proposal{
		ID: row.Int64("nid"), Bundle: row.Str("bundle"), BundleID: row.Str("bundle_id"), Path: row.Str(propPath),
		Actor: row.Str("actor"), TokenID: row.Str("token_id"), CreatedAt: row.Time("created_at"),
		ExpectedVersion: row.Int64("expected_version"), Episodes: int64s(row, "episodes"), State: row.Str("state"),
	}
	if row.Has("decided_at") {
		at := row.Time("decided_at")
		p.DecidedAt = &at
	}
	if row.Has("decided_by") {
		p.DecidedBy = row.Str("decided_by")
	}
	return p
}

// int64s is an i64-array property — `3` or `3.0`, as the engine answers an
// array written as i64 — nil when absent.
func int64s(row *Row, prop string) []int64 {
	raw, ok := row.Raw(prop)
	if !ok {
		return nil
	}
	var ns []float64
	if err := json.Unmarshal(raw, &ns); err != nil {
		row.fail(prop, err)
		return nil
	}
	out := make([]int64, len(ns))
	for i, n := range ns {
		if n != math.Trunc(n) {
			row.fail(prop, fmt.Errorf("%g is not a whole number", n))
			return nil
		}
		out[i] = int64(n)
	}
	return out
}

// DecideProposal decides the proposal id — pending no more: published or
// refused — in one request, and records its row last, under the same lane.
// The lane holds only while the proposal still waits, so a request sent again
// finds it decided: it answers false and writes nothing — no row, no
// counter. decided_by is the row's actor. b's id and the path are what the
// audit row names, and the lane checks them against the proposal: an unknown
// id, or another bundle's or path's, is ErrNotFound with nothing written. A
// word that is neither decision is ErrInvalidProposalDecision, and nothing is
// sent.
func (r *Repo) DecideProposal(ctx context.Context, id int64, bundleID, path, decision string, audit AuditRow) (decided bool, err error) {
	const op = "decide proposal"
	if decision != ProposalPublished && decision != ProposalRefused {
		return false, fmt.Errorf("%w: a decision is %q or %q", ErrInvalidProposalDecision, ProposalPublished, ProposalRefused)
	}
	slug, err := r.bundleSlug(ctx, bundleID)
	if err != nil {
		return false, fmt.Errorf("%s: %w", op, err)
	}
	w := newWrite("decide_proposal")
	ids := w.I64s("ids", []int64{id})
	// The proposal at that bundle and path, whatever its state: what tells
	// a proposal decided already from one that is not there.
	w.Bind("any", ByID(ids,
		helix.PredEq("bundle_id", w.Str("bundle_id", bundleID)),
		helix.PredEq(propPath, w.Str(propPath, path))))
	w.When("p", "any", Of("any", helix.PredEq("state", w.Str("pending", ProposalPending))))
	w.Set("d", "p", "p", helix.Props{
		helix.Prop("state", w.Str("decision", decision)),
		helix.Prop("decided_at", helix.ExprTimestamp()),
		helix.Prop("decided_by", w.Str("decided_by", audit.Actor)),
	})
	audit.Action = ActionProposalDecide
	w.CounterIf("d", helixdb.AuditCounter)
	w.AuditIf("d", audit, &Bundle{ID: bundleID, Slug: slug}, path, map[string]any{"proposal": id, "decision": decision})
	ans, err := r.Send(ctx, w)
	if err != nil {
		return false, fmt.Errorf("%s: %w", op, err)
	}
	switch {
	case ans.Has("d"):
		return true, nil
	case ans.Has("any"):
		return false, nil
	}
	return false, fmt.Errorf("%w: no proposal %d at that bundle and path", ErrNotFound, id)
}
