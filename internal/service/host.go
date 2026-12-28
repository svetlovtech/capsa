package service

// The Host over the service: what the core offers a plugin (sdk.Host). No door calls it — a plugin's code does,
// given the service as its Host by the composition root. Every method is the service's own rule under another
// name: the one write path, visible, filterOf, the best-effort row, the provider, the wake and the byte budget.

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
	"github.com/svetlovtech/capsa/sdk"
)

// The service is the Host.
var _ sdk.Host = (*Service)(nil)

// ErrLeaseRulesDisagree refuses a plugin's write whose options name two lease rules: ExceptLeaseOf exempts the
// holder it names and AnyLeaseRefuses refuses whoever holds. The sdk declares no error of its own — the kind of
// a refusal is the core's — so this is the service's, answered before anything is written.
var errLeaseRulesDisagree = errors.New("capsa: ExceptLeaseOf and AnyLeaseRefuses disagree")

// tokenOf is the token a caller names, as the service's own checks read it: the scopes, the restriction,
// the id and the name. Nothing else of a stored token is rebuilt — a plugin's write needs none of it.
func tokenOf(c *sdk.Caller) *store.Token {
	return &store.Token{ID: c.ID, Name: c.Name, Scopes: c.Scopes, BundleIDs: c.BundleIDs, AllBundles: len(c.BundleIDs) == 0}
}

// bundleOf is the view a plugin reads of a stored bundle.
func bundleOf(b *store.Bundle) sdk.Bundle {
	return sdk.Bundle{ID: b.ID, Slug: b.Slug, Title: b.Title, Description: b.Description, OKFVersion: b.OKFVersion,
		CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt}
}

// Put is the one write through the one write path: the bundle is read again by its slug, under the
// caller's restriction, and must be the one the caller named by its id — a bundle made anew under the
// slug, or renamed, answers as an unknown one. The concept is stored by its file (ID and Content), as
// every door stores it: the conditions are the plugin's (sdk.WriteOptions), the row's actor the caller's.
func (s *Service) Put(ctx context.Context, c sdk.Caller, b sdk.Bundle, concept okf.Concept, o sdk.WriteOptions) (sdk.WriteResult, error) { //nolint:gocritic // the contract's signature (sdk.Host): a plugin hands a caller and a bundle by value
	var out sdk.WriteResult
	tok := tokenOf(&c)
	stored, err := s.bundle(ctx, b.Slug)
	if err != nil {
		return out, err
	}
	if err := visible(tok, stored); err != nil {
		return out, err
	}
	if b.ID == "" || stored.ID != b.ID {
		return out, fmt.Errorf("%w: %s", ErrNoBundle, b.Slug)
	}
	// The bundle's policy stands before the write whatever lease rule the plugin sets: the janitor's
	// exemption is the janitor's own, and a plugin's write into a read-only bundle is refused as every
	// door's is.
	if err := writable(stored); err != nil {
		return out, err
	}
	opts, err := writeOptionsOf(o)
	if err != nil {
		return out, err
	}
	_, _, res, err := s.putConceptResult(ctx, tok, b.Slug, concept.ID, concept.Content, append(opts, inBundle(stored))...)
	return sdk.WriteResult{ID: res.ID, Changed: res.Changed, Version: res.Version, Created: res.Created}, err
}

// writeOptionsOf is the service's own options for a plugin's: the version's condition, the lease rule
// and the row. The chunks and the links are never the plugin's — the write makes them from the file.
// Two conditions that disagree are refused here, before anything is written.
func writeOptionsOf(o sdk.WriteOptions) ([]WriteOption, error) {
	if o.ExpectedVersion < 0 {
		return nil, fmt.Errorf("%w: %d; 0 creates only, a stored version is 1 or more", ErrInvalidVersion, o.ExpectedVersion)
	}
	if o.MustNotExist && o.ExpectedVersion > 0 {
		return nil, fmt.Errorf("%w: create-only with the expected version %d; the two conditions disagree — a concept at that version is there, and create-only refuses one that is", ErrInvalidVersion, o.ExpectedVersion)
	}
	var opts []WriteOption
	switch {
	case o.MustNotExist:
		opts = append(opts, ExpectVersion(0))
	case o.ExpectedVersion > 0:
		opts = append(opts, ExpectVersion(o.ExpectedVersion))
	}
	switch {
	case o.ExceptLeaseOf != "" && o.AnyLeaseRefuses:
		return nil, fmt.Errorf("%w: ExceptLeaseOf %q and AnyLeaseRefuses", errLeaseRulesDisagree, o.ExceptLeaseOf)
	case o.ExceptLeaseOf != "":
		opts = append(opts, holdingLease(o.ExceptLeaseOf))
	case o.AnyLeaseRefuses:
		opts = append(opts, asJanitor())
	}
	if o.Handoff != "" {
		opts = append(opts, withHandoff(o.Handoff))
	}
	if o.Audit != nil {
		action := o.Audit.Action
		if action == "" {
			action = store.ActionConceptPut
		}
		opts = append(opts, auditAs(action, o.Audit.Extra))
	}
	return opts, nil
}

// BundleFor is the bundle a slug names under the caller's restriction: an unknown one and a foreign one
// answer alike (visible). It is BundleForRow — the one read of a row — in the view a plugin reads.
func (s *Service) BundleFor(ctx context.Context, c sdk.Caller, slug string) (sdk.Bundle, error) { //nolint:gocritic // the contract's signature (sdk.Host)
	b, err := s.BundleForRow(ctx, tokenOf(&c), slug)
	if err != nil {
		return sdk.Bundle{}, err
	}
	return bundleOf(b), nil
}

// FilterFor is the search's filter as the service makes it for the caller (filterOf), with nothing of a
// query in it: BundleIDs are the token's alone, and a plugin narrows the rest.
func (s *Service) FilterFor(c sdk.Caller) sdk.Filter { //nolint:gocritic // the contract's signature (sdk.Host)
	f := filterOf(&Query{}, tokenOf(&c))
	// The restriction handed to a plugin is a copy: a plugin changes the filter it was handed as it
	// will, and the caller's — the token's — stays what the token says.
	f.BundleIDs = slices.Clone(f.BundleIDs)
	return f
}

// Audit is the one best-effort row (auditNote): identifiers only, the actor the caller's. The row stands in
// the store of the bundle's own database when the base has one, as the writes of that base do; with no
// bundle named, in the home's. The destination is read under the context the row is written under — one a
// request's end does not cancel — and is bounded as the row is (journalWriteTimeout): a database that cannot be
// reached in time is a row not written: never a row of the home's for a bundle that has a database of its own.
func (s *Service) Audit(ctx context.Context, c sdk.Caller, action, bundleID, path string, detail sdk.Detail) { //nolint:gocritic // the contract's signature (sdk.Host)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), journalWriteTimeout)
	defer cancel()
	repo, err := s.auditRepo(ctx, bundleID)
	if err != nil {
		// The line names the action, the bundle and the path and no error text: the base's database is
		// not reached for a reason of its own, and the row is best-effort — the write it tells of stands.
		s.logger.Warn("capsa: audit row not written; the bundle's database was not reached", "action", action, "bundle", bundleID, "path", path)
		return
	}
	s.auditNote(ctx, repo, c.ID, c.Name, action, bundleID, path, detail)
}

// auditRepo is the store a best-effort row of a bundle is written to: the home's, unless the setting is on
// and the registry names a database of the base's own — then that base's store, or the error of the one
// that could not be reached. The home answers for a bundle without a database of its own, and for a
// bundle the registry does not name.
func (s *Service) auditRepo(ctx context.Context, bundleID string) (store.Store, error) {
	if bundleID == "" || !s.cfg.DatabasePerBase || s.baseStores == nil {
		return s.repo, nil
	}
	rows, _, err := s.repo.BundleDatabases(ctx, []string{bundleID}, "", 2)
	if err != nil {
		return nil, fmt.Errorf("the base's database is not read: %w", err)
	}
	if len(rows) == 0 || rows[0].Database == "" {
		return s.repo, nil
	}
	st, err := s.storeOf(ctx, &rows[0].Bundle)
	if err != nil {
		return nil, fmt.Errorf("the base's database is not opened: %w", err)
	}
	return st, nil
}

// Embed is the configured provider, as a plugin reads it; nil when none is.
func (s *Service) Embed() sdk.Embedder {
	if s.embed == nil {
		return nil
	}
	return embedder{s.embed}
}

// embedder is the provider behind the sdk's Embedder: the kinds are the sdk's words.
type embedder struct{ p embed.Provider }

func (e embedder) Embed(ctx context.Context, texts []string, kind sdk.EmbedKind) ([][]float32, error) {
	k := embed.Query
	if kind == sdk.EmbedDocument {
		k = embed.Document
	}
	return e.p.Embed(ctx, texts, k) //nolint:wrapcheck // the provider's error as the doors read it
}

func (e embedder) Dim() int     { return e.p.Dim() }
func (e embedder) Name() string { return e.p.Name() }

// Wake tells the change feed's reader that something changed, never what: the signal the server set
// (SetWake) is pinged, as a store pings it after a write. A service nobody set the signal of wakes nobody.
func (s *Service) Wake() {
	if s.wake != nil {
		s.wake.Ping()
	}
}

// Fit says whether an answer stands under the byte budget — the measure of every door's budget. A value that
// does not encode fits nothing whatever the budget: sdk.FitsBudget refuses it by the encoding, never by a size.
func (s *Service) Fit(v any) bool {
	return sdk.FitsBudget(v, s.cfg.MaxResultBytes)
}
