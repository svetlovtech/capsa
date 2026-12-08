package service

// A concept's write: the expected version, the decision on what the store has, the one request, and what follows it

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// PutConcept stores a concept from its whole file content: a new concept, or
// a new version of an existing one. Unchanged content is a no-op, and the
// view says so (Changed false, with the stored version). The concept is
// chunked and embedded at once when the provider answers; when it does not,
// the chunks wait for the worker. ExpectVersion refuses the write when the
// concept is not at the version the caller read. A Task — written, or
// overwritten — is refused with store.ErrLeaseHeld while another token holds
// its lease: a claimed task is changed by its holder's hand only (the
// transitions and the janitor pass their own rule). The trust rule holds on
// every put: a `verified` event that is added or changed takes `admin`
// (mayVerify), and a put whose text differs from the stored file while
// `generated.at` did not move is a generation capsa stamps, so the concept
// reads as unverified until a person confirms it again (newGeneration; an
// identical re-put is a no-op). The write is one request — the concept, its
// chunks, its links, the episodes it cites and its audit row, last — and a
// write that creates the path links, in a second step, the concepts that
// linked to it while it was missing.
func (s *Service) PutConcept(ctx context.Context, tok *store.Token, slug, conceptPath, content string, opts ...WriteOption) (*ConceptView, bool, error) {
	v, created, _, err := s.putConceptResult(ctx, tok, slug, conceptPath, content, opts...)
	return v, created, err
}

// putConceptResult is PutConcept with what the write answered beside the view: the
// store's result, which carries the note of a write that left a handoff.
func (s *Service) putConceptResult(ctx context.Context, tok *store.Token, slug, conceptPath, content string, opts ...WriteOption) (*ConceptView, bool, store.UpsertConceptResult, error) {
	var res store.UpsertConceptResult
	o := writeOpts(opts)
	if o.versionChecked && o.expectedVersion < 0 {
		return nil, false, res, fmt.Errorf("%w: %d; 0 creates only, a stored version is 1 or more", ErrInvalidVersion, o.expectedVersion)
	}
	if err := ValidatePath(conceptPath); err != nil {
		return nil, false, res, err
	}
	p := NormalizePath(conceptPath)
	c, err := parse(p, content)
	if err != nil {
		return nil, false, res, err
	}
	if err := mayWrite(tok); err != nil {
		return nil, false, res, err
	}
	// The episodes a write cites are merged into the file before it is
	// stored: the merged file is the version.
	if c, err = withDerivedFrom(p, content, c, o); err != nil {
		return nil, false, res, err
	}
	b, row, res, err := s.writeConcept(ctx, tok, slug, p, c, o)
	if err != nil {
		return nil, false, res, err
	}
	v, created, err := s.written(ctx, b, row, res)
	return v, created, res, err
}

// writeAttempts bounds the optimistic write: a write without an expected
// version whose pre-read went stale is read again and decided again this
// many times, then it answers the conflict.
const writeAttempts = 4

// writeConcept is a concept write on the store: a read, the decisions on
// what it saw, and ONE request — the concept, its chunks, its links, the
// episodes it cites and the audit row, the request's last entry — so
// everything here lands together or not at all, and a refused row takes
// the write back with it.
//
// The read is not locked. It holds because the write carries the version it
// saw: a write without an expected version passes the version its pre-read
// found (create-only when it found nothing), so two writers that read the
// same version cannot both pass — what the row lock made one step is now
// read, decide, write, and a stale answer comes back as a conflict. The
// service answers it with a new pre-read and a new decision (writeAttempts);
// a checked write answers the conflict at once, as the caller asked.
//
// The bundle is a stored one or a draft the request creates: a refused
// write leaves no empty bundle behind. A caller that resolved the bundle and
// read the path hands both (inBundle, justRead): the bundle is not looked up
// again, and the first round decides on what it saw — a stored bundle's
// pre-read and its slug are round trips for nothing otherwise.
func (s *Service) writeConcept(ctx context.Context, tok *store.Token, slug, p string, c *okf.Concept, o writeOptions) (*store.Bundle, *store.Concept, store.UpsertConceptResult, error) {
	var res store.UpsertConceptResult
	b, known, knownNow, err := s.writeBundle(ctx, tok, slug, o)
	if err != nil {
		return nil, nil, res, err
	}
	var row, stored *store.Concept
	for range writeAttempts {
		c, row, stored, err = s.decideConcept(ctx, tok, b, p, c, o, known, knownNow)
		known, knownNow = nil, false
		if err != nil {
			return nil, nil, res, err
		}
		res, err = s.repo.UpsertConceptIn(ctx, row, b, tok.Name, storeWrite(tok, o, c, stored))
		if !errors.Is(err, store.ErrVersionConflict) || o.versionChecked {
			break // the write's answer: a checked conflict, a lease, a failure — or the write itself
		}
		// An unchecked write that met another: read again, decide again.
	}
	if err != nil {
		return nil, nil, res, s.writeAnswer(ctx, tok, stored, err)
	}
	return s.storedBundleOf(ctx, slug, b), row, res, nil
}

// writeBundle is the bundle a write goes into, and what the caller read of
// the path: the bundle and the read it hands (o.resolved), else the bundle
// looked up for a write — a stored one, or the draft the request creates.
func (s *Service) writeBundle(ctx context.Context, tok *store.Token, slug string, o writeOptions) (b *store.Bundle, known *store.Concept, knownNow bool, err error) {
	if r := o.resolved; r != nil {
		b, known, knownNow = r.bundle, r.stored, r.read
	}
	if b == nil {
		b, err = s.bundleForWrite(ctx, tok, slug)
	}
	return b, known, knownNow, err
}

// writeAnswer is the error of a write that did not land, as the caller reads
// it: a lease another token holds names the holder; a version conflict is
// the write's own answer; anything else is the store's, named.
func (s *Service) writeAnswer(ctx context.Context, tok *store.Token, stored *store.Concept, err error) error {
	switch {
	case errors.Is(err, store.ErrLeaseHeld):
		return s.leaseHeldOn(ctx, stored, tok)
	case errors.Is(err, store.ErrVersionConflict):
		// The write's own answer, worded already: a prefix would bury the
		// conflict.
		return err
	default:
		return fmt.Errorf("put concept: %w", err)
	}
}

// storedBundleOf is the bundle as stored: one the write itself created is a
// draft no request knows the id of, so it is read again; any other is the
// one given.
func (s *Service) storedBundleOf(ctx context.Context, slug string, b *store.Bundle) *store.Bundle {
	if !fresh(b) {
		return b
	}
	if made, err := s.bundle(ctx, slug); err == nil {
		return made
	}
	return b
}

// decideConcept reads what a write meets — the concept it overwrites, if
// there is one; nil for a new path — and judges it: the type rule, the trust
// rule, the episodes it cites. It answers the concept to store (the
// generation rule may have restamped the file), the row to write and what
// the write met. What the caller read a moment ago (known, when knownNow) is
// the read: of a stored bundle the concept is read by its key alone, and of
// a draft — whose id no request knows — by the bundle, as before.
func (s *Service) decideConcept(ctx context.Context, tok *store.Token, b *store.Bundle, p string, c *okf.Concept, o writeOptions, known *store.Concept, knownNow bool) (next *okf.Concept, row, stored *store.Concept, err error) {
	stored, err = s.metConcept(ctx, b, p, known, knownNow)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := mayVerify(tok, stored, c); err != nil {
		return nil, nil, nil, err
	}
	if err := s.checkCitedEpisodes(ctx, b, p, o, stored); err != nil {
		return nil, nil, nil, err
	}
	c, row, err = s.rowToWrite(tok, b, p, c, stored)
	if err != nil {
		return nil, nil, nil, err
	}
	return c, row, stored, nil
}

// metConcept is what a write meets — the concept it overwrites, if there is
// one; nil for a new path. What the caller read a moment ago (known, when
// knownNow) is the read: of a stored bundle the concept is read by its key
// alone, and of a draft — whose id no request knows — by the bundle, as
// before.
func (s *Service) metConcept(ctx context.Context, b *store.Bundle, p string, known *store.Concept, knownNow bool) (stored *store.Concept, err error) {
	switch {
	case knownNow:
		return known, nil
	case fresh(b):
		stored, err = s.repo.GetConcept(ctx, b.ID, p)
	default:
		stored, err = s.repo.GetConceptOf(ctx, b, p)
	}
	switch {
	case err == nil:
	case errors.Is(err, store.ErrNotFound):
		stored = nil // a new path
	default:
		return nil, fmt.Errorf("put concept: %w", err)
	}
	return stored, nil
}

// checkCitedEpisodes is the two rules a write that cites episodes
// (DerivedFrom) meets: every id is an episode of this bundle — a foreign one
// is not provenance, and the write is refused with nothing stored — and a
// human-reviewed concept is not rewritten by it (ErrHumanReviewed).
func (s *Service) checkCitedEpisodes(ctx context.Context, b *store.Bundle, p string, o writeOptions, stored *store.Concept) error {
	if o.derivedFrom == nil {
		return nil
	}
	if stored != nil && stored.TrustTier == okf.TrustHumanReviewed {
		return fmt.Errorf("%w: %s; write the new claim as a draft beside it (memory_put with "+
			"expected_version 0 and status draft, x-capsa-conflicts-with naming %s) and open a review task with task_create for both paths",
			ErrHumanReviewed, p, p)
	}
	ids := o.episodes()
	mine, err := s.repo.EpisodeIDsOfBundle(ctx, b.ID, ids)
	if err != nil {
		return fmt.Errorf("put concept: %w", err)
	}
	if len(mine) != len(ids) {
		return fmt.Errorf("%w: an episode cited in derived_from is not an episode of bundle %s", store.ErrNotFound, b.Slug)
	}
	return nil
}

// rowToWrite is the concept to store and its row, under the generation rule:
// a put whose text differs from the stored file while `generated.at` did not
// move is a generation capsa stamps — the file is read again with its stamp,
// and stored as that.
func (s *Service) rowToWrite(tok *store.Token, b *store.Bundle, p string, c *okf.Concept, stored *store.Concept) (next *okf.Concept, row *store.Concept, err error) {
	row = s.conceptRow(b.ID, c)
	if stored == nil {
		return c, row, nil
	}
	content, stamp, err := s.newGeneration(tok, stored, row.Content, c)
	if err != nil {
		return nil, nil, err
	}
	if stamp {
		// capsa authors this generation: the file is read again with its
		// stamp, and stored as that.
		if c, err = parse(p, content); err != nil {
			return nil, nil, fmt.Errorf("stamp generation: %w", err)
		}
		row = s.conceptRow(b.ID, c)
	}
	return c, row, nil
}

// storeWrite is the repository's view of the write: the caller's options,
// what the write replaces in the same request — the chunks, the concept's
// own links, the episodes its file cites — and the audit row. The detail
// carries identifiers only.
func storeWrite(tok *store.Token, o writeOptions, c *okf.Concept, stored *store.Concept) store.WriteOptions {
	so := o.storeOptions(tok)
	so.Chunks, so.Links, so.DerivedFrom = chunkInputs(c.Body), linkInputs(c), citedEpisodes(c)
	if !o.versionChecked {
		// The version the pre-read saw, create-only when it saw nothing: the
		// decisions above were made on it, and a write over another writer's
		// version is refused and made again.
		if stored == nil {
			so.MustNotExist = true
		} else {
			so.ExpectedVersion = stored.Version
		}
	}
	// The lease invariant: a claimed task is changed by its holder's hand
	// only. A put of a Task — or of anything over a Task — is refused while
	// a lease another token holds sits on it. A transition names its own
	// token and the janitor its rule; every other caller is judged by the
	// token it carries — and one that carries none holds no lease, so any
	// lease at all refuses its write (the CLI's system token: `capsa lint
	// --slug --fix` leaves a claimed task alone, as `okf_lint` does). The
	// janitor is the one writer without a token that changes a task somebody
	// held, and it is no door: `ExpireTaskLeases` removes the lease that ran
	// out — on the server's clock — before the write, which then runs under
	// the strictest rule, so a live lease, or a claim that landed after the
	// expiry, refuses it.
	if c.Type == okf.TaskType || (stored != nil && stored.Type == okf.TaskType) {
		switch {
		case o.exceptLeaseOf != "", o.anyLeaseRefuses:
			// The caller named its rule: a transition, or the janitor.
		case tok.ID == "":
			so.AnyLeaseRefuses = true
		default:
			so.ExceptLeaseOf = tok.ID
		}
	}
	return so
}

// written is what comes after a write committed: a write that created the
// path links the concepts that linked to it while it was missing (its second
// step — a failure there is a warning: the concept stands, and its inbound
// links wait for the next write of theirs or the relink pass at start), the
// concept is indexed when it changed, and the view of it says whether it did.
func (s *Service) written(ctx context.Context, b *store.Bundle, row *store.Concept, res store.UpsertConceptResult) (*ConceptView, bool, error) {
	if res.Created {
		if _, err := s.repo.RelinkBundle(ctx, b.Slug, row.Path, linksOfStored); err != nil {
			s.logger.Warn("capsa: concept stored, the links into it wait for the next write of theirs or the relink pass", "path", oneLine(row.Path), "error", oneLine(shortErr(err)))
		}
	}
	if res.Changed {
		if err := s.indexConcept(ctx, res.ID); err != nil {
			s.logger.Warn("capsa: concept stored, embedding deferred", "path", oneLine(row.Path), "error", oneLine(err.Error()))
		}
	}
	row.ID, row.Version = res.ID, res.Version
	v, err := s.view(ctx, b, row)
	if v != nil {
		v.Changed = res.Changed
	}
	return v, res.Created, err
}

// oneLine keeps a value of the request on one line of the log: a path is the
// caller's to write, and a line break in it — or in an error's text — would
// forge a line of the log. Carriage return and line feed replaced through
// two strings.ReplaceAll is the shape CodeQL's go/log-injection reads as a
// sanitizer (looked up 2026-12-07).
func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	return strings.ReplaceAll(s, "\n", " ")
}

// leaseHeldOn words a put refused because another token holds the lease of
// the task it writes: the holder and until when — identifiers — and the way
// out. When the lease moved on between the refusal and this read, the bare
// answer is the true one.
func (s *Service) leaseHeldOn(ctx context.Context, c *store.Concept, tok *store.Token) error {
	lease, has, err := s.repo.GetTaskLease(ctx, c.ID)
	if err != nil || !has || lease.TokenID == tok.ID {
		return store.ErrLeaseHeld
	}
	return fmt.Errorf("%w: %s is held by %s until %s; the task tools write a claimed task, and a put writes it once it is free",
		store.ErrLeaseHeld, c.Path, lease.Holder, lease.LeaseUntil.UTC().Format(time.RFC3339))
}

// DeprecateConcept marks a concept deprecated in its own frontmatter, with
// an optional replacement, and stores that as a new version. ExpectVersion
// is checked as on PutConcept; without one, the write is conditional on the
// version this deprecation itself read. Deprecating a concept that is
// deprecated already changes nothing: the view says so (Changed false).
func (s *Service) DeprecateConcept(ctx context.Context, tok *store.Token, slug, conceptPath, supersededBy string, opts ...WriteOption) (*ConceptView, error) {
	if o := writeOpts(opts); o.versionChecked && o.expectedVersion < 1 {
		// "Must not exist" on a deprecation is a contradiction: the concept
		// is what is being deprecated.
		return nil, fmt.Errorf("%w: %d; a deprecation needs a stored version, 1 or more", ErrInvalidVersion, o.expectedVersion)
	}
	p := NormalizePath(conceptPath)
	if supersededBy != "" {
		supersededBy = "/" + strings.Trim(supersededBy, "/")
		if !strings.HasSuffix(supersededBy, ".md") {
			supersededBy += ".md"
		}
	}
	c, err := s.GetConcept(ctx, tok, slug, p)
	if err != nil {
		return nil, err
	}
	content, err := setFrontmatterKeys(c.Content, map[string]string{"status": "deprecated", "superseded_by": supersededBy})
	if err != nil {
		return nil, fmt.Errorf("deprecate %s: %w", p, err)
	}
	v, _, err := s.PutConcept(ctx, tok, slug, p, content, append(orExpected(opts, c.Version), auditAs("concept.deprecate", nil))...)
	if err != nil {
		return nil, err
	}
	return v, nil
}
