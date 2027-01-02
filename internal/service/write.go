package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// PutConcept stores a concept from its whole file content: a new concept, or a new version of an
// existing one; unchanged content is a no-op (Changed false). The concept is chunked and embedded at once
// when the provider answers; when it does not, the chunks wait for the worker. ExpectVersion refuses the
// write when the concept is not at the version the caller read. A Task is refused with store.ErrLeaseHeld
// while another token holds its lease. A `verified` event that is added or changed takes `admin`
// (mayVerify); a put whose text differs while `generated.at` did not move is a generation capsa stamps,
// so the concept reads as unverified. The write is one request; a write that creates the path links, in a
// second step, the concepts that linked to it while it was missing.
func (s *Service) PutConcept(ctx context.Context, tok *store.Token, slug, conceptPath, content string, opts ...WriteOption) (*ConceptView, bool, error) {
	v, created, _, err := s.putConceptResult(ctx, tok, slug, conceptPath, content, opts...)
	return v, created, err
}

// putConceptResult is PutConcept with the store's result beside the view.
func (s *Service) putConceptResult(ctx context.Context, tok *store.Token, slug, conceptPath, content string, opts ...WriteOption) (*ConceptView, bool, store.UpsertConceptResult, error) {
	var res store.UpsertConceptResult
	o := writeOpts(opts)
	if o.versionChecked && o.expectedVersion < 0 {
		return nil, false, res, fmt.Errorf("%w: %d; 0 creates only, a stored version is 1 or more", ErrInvalidVersion, o.expectedVersion)
	}
	if err := validatePath(conceptPath); err != nil {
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
	b, row, res, err := s.writeConcept(ctx, tok, slug, p, c, o)
	if err != nil {
		// The store's call failed — it refused, or its answer did not arrive: the commit's outcome is the error's to
		// say — and a result is read only where the store answered without one.
		return nil, false, store.UpsertConceptResult{}, err
	}
	v, created, err := s.written(ctx, b, row, res, o.noIndex)
	if err != nil {
		// The store committed the write and the view read after it failed: said apart, the view's error carried.
		return v, created, res, &viewUnreadError{err}
	}
	return v, created, res, nil
}

// viewUnreadError is the failure of the view read after a write the store committed: the write stands, the result
// beside the error is the store's own, and the error carries the view's — its words, its sentinels.
type viewUnreadError struct{ err error }

func (e *viewUnreadError) Error() string { return e.err.Error() }
func (e *viewUnreadError) Unwrap() error { return e.err }

// writeAttempts bounds the optimistic write: a pre-read that went stale is read
// again and decided again this many times, then it answers the conflict.
const writeAttempts = 4

// writeConcept is a concept write on the store: a read, the decisions on what it saw, and ONE request —
// the concept, its chunks, its links and the audit row, the request's last entry —
// so everything here lands together or not at all.
//
// The read is not locked. It holds because the write carries the version it saw: two writers that read
// the same version cannot both pass, and a stale answer comes back as a conflict, answered with a new
// pre-read (writeAttempts) unless the caller's write is a checked one — or went out as a creation: its
// read met nothing, so its conflict says a concept stands at the path now, and that refusal is the
// write's answer. To read again would be to meet the rival and write over it.
//
// The bundle is a stored one or a draft the request creates: a refused write leaves no empty bundle behind.
// The store is the base's (storeOf, on the row the write's bundle resolved to): a base in a database of its
// own is written there, and the registry that names the database stays the home's.
func (s *Service) writeConcept(ctx context.Context, tok *store.Token, slug, p string, c *okf.Concept, o writeOptions) (*store.Bundle, *store.Concept, store.UpsertConceptResult, error) { //nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
	var res store.UpsertConceptResult
	b, known, knownNow, err := s.resolveWrite(ctx, tok, slug, o)
	if err != nil {
		return nil, nil, res, err
	}
	// The policy stands before the lease is asked. The janitor is not refused: it undoes a lease that
	// ran out, and a task left claimed would be left alone by the import for good.
	if !o.anyLeaseRefuses {
		if err := writable(b); err != nil {
			return nil, nil, res, err
		}
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, nil, res, err
	}
	var row, stored *store.Concept
	var next *okf.Concept
	// attempts counts the passes made in the store the base is in now: a write sent again into the base's
	// database starts a count of its own, so the version conflicts met in the home leave it every attempt. The
	// file as parsed stands apart: a decision that fails answers no concept, and the next pass reads it again.
	parsed := c
	// A pass sent again after a move reads again where the write goes — except for a write whose caller read the
	// path free: that one is a creation wherever it is sent, and the store there refuses it over a concept that
	// stands, as the store here would. The write's own condition answers a pre-read that went stale.
	freeKnown := o.resolved != nil && o.resolved.read && o.resolved.stored == nil
	attempts, moved := 0, false
	for attempts < writeAttempts {
		attempts++
		next, row, stored, err = s.decideConcept(ctx, tok, repo, b, p, parsed, known, knownNow, o.keepGeneration)
		known, knownNow = nil, freeKnown
		if err != nil {
			// The home may hold nothing of the concept because the base moved since the store was chosen: the
			// registry is asked, and the write is read and decided again in the database it names.
			current, other, merr := s.askMoved(ctx, b, moved)
			if merr != nil {
				return nil, nil, res, merr
			}
			if other != nil {
				b, repo, moved, attempts = current, other, true, 0
				continue
			}
			return nil, nil, res, err
		}
		// Beside the lease's rule, before the store is asked: the receipt is the addressee's alone, and a refusal
		// here writes no row.
		if err := mayWriteReceipt(tok, stored, next, o.taskFields); err != nil {
			return nil, nil, res, err
		}
		so := storeWrite(tok, &o, next, stored, bundleManifest(b))
		res, err = repo.UpsertConceptIn(ctx, row, b, tok.Name, so)
		if errors.Is(err, store.ErrMoved) && !moved {
			// The base was moved while the write waited at its row: nothing landed here, and the registry
			// names the database now. The write runs there from its read, once.
			current, other, merr := s.movedTo(ctx, b)
			if merr != nil {
				return nil, nil, res, merr
			}
			b, repo, moved, attempts = current, other, true, 0
			continue
		}
		if !errors.Is(err, store.ErrVersionConflict) || o.versionChecked || so.MustNotExist {
			break // the write's answer: a checked conflict, a creation's, a lease, a failure — or the write itself
		}
		// An unchecked write that met a concept, moved on since: read again, decide again.
	}
	if err != nil {
		return nil, nil, store.UpsertConceptResult{}, s.writeAnswer(ctx, repo, tok, stored, err)
	}
	return s.storedBundleOf(ctx, slug, b), row, res, nil
}

// resolveWrite is the bundle a write goes into, and what the caller read of the path: the bundle and
// the read it hands (o.resolved), else the bundle looked up for a write.
func (s *Service) resolveWrite(ctx context.Context, tok *store.Token, slug string, o writeOptions) (b *store.Bundle, known *store.Concept, knownNow bool, err error) { //nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
	if r := o.resolved; r != nil {
		b, known, knownNow = r.bundle, r.stored, r.read
	}
	if b == nil {
		b, err = s.bundleForWrite(ctx, tok, slug)
	}
	return b, known, knownNow, err
}

// writeAnswer is the error of a write that did not land: a lease another
// token holds names the holder; a version conflict is the write's own answer.
func (s *Service) writeAnswer(ctx context.Context, repo store.Store, tok *store.Token, stored *store.Concept, err error) error {
	switch {
	case errors.Is(err, store.ErrLeaseHeld):
		return s.leaseHeldOn(ctx, repo, stored, tok)
	case errors.Is(err, store.ErrVersionConflict):
		// The write's own answer, worded already: a prefix would bury the conflict.
		return err
	default:
		return fmt.Errorf("put concept: %w", err)
	}
}

// storedBundleOf is the bundle as stored: one the write itself created is a
// draft no request knows the id of, so it is read again. The draft's flag is
// not carried over — whether the write made the bundle is the store's answer.
func (s *Service) storedBundleOf(ctx context.Context, slug string, b *store.Bundle) *store.Bundle {
	if !fresh(b) {
		return b
	}
	if made, err := s.bundle(ctx, slug); err == nil {
		return made
	}
	return b
}

// decideConcept reads what a write meets — the concept it overwrites, nil for a new path — and judges
// it: the type rule, the trust rule, and the rank's — a task's file that carried the stored rank along
// writes none, so the board's move stands. It answers the concept to store, the row to write and what
// the write met. What the caller read a moment ago (known, when knownNow) is the read.
func (s *Service) decideConcept(ctx context.Context, tok *store.Token, repo store.Store, b *store.Bundle, p string, c *okf.Concept, known *store.Concept, knownNow, keepGeneration bool) (next *okf.Concept, row, stored *store.Concept, err error) {
	stored, err = s.metConcept(ctx, repo, b, p, known, knownNow)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := mayVerify(tok, stored, c); err != nil {
		return nil, nil, nil, err
	}
	c, row, err = s.rowToWrite(tok, b, p, c, stored, keepGeneration)
	if err != nil {
		return nil, nil, nil, err
	}
	if rankCarriedAlong(c, stored) {
		row.Rank = nil
	}
	return c, row, stored, nil
}

// metConcept is what a write meets — the concept it overwrites, nil for a new path — read now, or
// the caller's read when known.
func (s *Service) metConcept(ctx context.Context, repo store.Concepts, b *store.Bundle, p string, known *store.Concept, knownNow bool) (stored *store.Concept, err error) {
	switch {
	case knownNow:
		return known, nil
	case fresh(b):
		stored, err = repo.GetConcept(ctx, b.ID, p)
	default:
		// A write meets a concept in the trash too: a write of its path makes it live again, and an unchecked
		// write must reach the store with the row's version — a creation alone is still refused there, and so is
		// the write whose caller named the version: the store judges the trash inside the write itself, where a
		// delete that lands after this read is seen too.
		stored, err = repo.StoredConceptOf(ctx, b, p)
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

// rowToWrite is the concept to store and its row, under the generation rule of PutConcept. keepGeneration is the
// write whose body is the stored one's (keepingGeneration): the frontmatter changed alone, and no stamp is made.
func (s *Service) rowToWrite(tok *store.Token, b *store.Bundle, p string, c *okf.Concept, stored *store.Concept, keepGeneration bool) (next *okf.Concept, row *store.Concept, err error) {
	row = s.conceptRow(b.ID, c)
	if stored == nil {
		return c, row, nil
	}
	if keepGeneration && sameBody(stored.Content, row.Content) {
		return c, row, nil
	}
	content, stamp, err := s.newGeneration(tok, stored, row.Content, c)
	if err != nil {
		return nil, nil, err
	}
	if stamp {
		// capsa authors this generation: the file is read again with its stamp.
		if c, err = parse(p, content); err != nil {
			return nil, nil, fmt.Errorf("stamp generation: %w", err)
		}
		row = s.conceptRow(b.ID, c)
	}
	return c, row, nil
}

// sameBody says whether two files carry the same text under the badge: their bodies, byte for byte.
func sameBody(a, b string) bool {
	_, bodyA, okA := okf.SplitFrontmatter(a)
	_, bodyB, okB := okf.SplitFrontmatter(b)
	return okA && okB && bodyA == bodyB
}

// storeWrite is the repository's view of the write: the caller's options,
// what the write replaces in the same request, and the audit row. The detail
// carries identifiers only.
func storeWrite(tok *store.Token, o *writeOptions, c *okf.Concept, stored *store.Concept, m okf.Manifest) store.WriteOptions {
	so := o.storeOptions(tok)
	so.Chunks, so.Links = chunkInputs(c.Body), linkInputs(c, m)

	if !o.versionChecked {
		// The version the pre-read saw, create-only when it saw nothing: a write
		// over another writer's version is refused and made again.
		if stored == nil {
			so.MustNotExist = true
		} else {
			so.ExpectedVersion = stored.Version
		}
	}
	// A claimed task is changed by its holder's hand only: a put of a Task — or of anything over a Task —
	// is refused while a lease another token holds sits on it. A caller that carries no token holds no lease,
	// so any live lease refuses its write; the janitor alone removes the lease that ran out before its write.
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

// written is what comes after a write committed: a write that created the path links the concepts
// that linked to it while it was missing (a failure there is a warning), and the concept is indexed
// when it changed.
func (s *Service) written(ctx context.Context, b *store.Bundle, row *store.Concept, res store.UpsertConceptResult, noIndex bool) (*ConceptView, bool, error) {
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, false, err
	}
	if res.Created {
		m := bundleManifest(b)
		if _, err := repo.RelinkBundle(ctx, b.Slug, row.Path, func(src store.RelinkSource) ([]store.LinkInput, error) {
			return linksOfStored(src, m)
		}); err != nil {
			s.logger.Warn("capsa: concept stored, the links into it wait for the next write of theirs or the relink pass", "path", oneLine(row.Path), "error", oneLine(shortErr(err)))
		}
	}
	if res.Changed && !noIndex {
		if err := s.indexConcept(ctx, repo, res.ID); err != nil {
			s.logger.Warn("capsa: concept stored, embedding deferred", "path", oneLine(row.Path), "error", oneLine(err.Error()))
		}
	}
	row.ID, row.Version = res.ID, res.Version
	v, err := s.view(ctx, b, row)
	if v != nil {
		v.Changed, v.Created = res.Changed, res.Created
		// The base the service made itself, or the row this request inserted: a draft's flag says nothing — a write
		// that finds the bundle another request made meanwhile did not make it.
		v.BundleCreated, v.Dangling = b.Made || res.BundleCreated, s.danglingOf(ctx, repo, b, row)
	}
	return v, res.Created, err
}

// danglingOf answers the paths the links of a stored file name that lead nowhere: the links read as the relink
// pass reads them, asked of the base's store by their keys in one request. A target that stands not, or stands in
// the trash, leads nowhere, as it makes no edge; a URL and a path that leaves the base are no link to a concept and
// are not asked. In the order of the file, each path once. A read that fails is a warning and answers nothing.
func (s *Service) danglingOf(ctx context.Context, repo store.Store, b *store.Bundle, row *store.Concept) []string {
	links, err := linksOfStored(store.RelinkSource{Path: row.Path, Content: row.Content}, bundleManifest(b))
	if err != nil || len(links) == 0 {
		return nil
	}
	var paths, keys []string
	seen := make(map[string]bool, len(links))
	for _, l := range links {
		if !seen[l.Path] {
			seen[l.Path] = true
			paths, keys = append(paths, l.Path), append(keys, b.Slug+"/"+l.Path)
		}
	}
	meta, err := repo.ConceptMeta(ctx, keys)
	if err != nil {
		s.logger.Warn("capsa: concept stored, the links that lead nowhere were not read", "path", oneLine(row.Path), "error", oneLine(shortErr(err)))
		return nil
	}
	stands := make(map[string]bool, len(meta))
	for _, m := range meta {
		stands[m.Key] = true
	}
	var out []string
	for i, k := range keys {
		if !stands[k] {
			out = append(out, paths[i])
		}
	}
	return out
}

// oneLine keeps a value of the request on one line of the log: a line break in a path or in an
// error's text would forge a line of the log. The two strings.ReplaceAll is the shape CodeQL's
// go/log-injection reads as a sanitizer (looked up 2026-12-07).
func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	return strings.ReplaceAll(s, "\n", " ")
}

// leaseHeldOn words a put refused because another token holds the lease of the task it writes: the
// holder and until when. When the lease moved on between the refusal and this read, the bare answer is the true one.
func (s *Service) leaseHeldOn(ctx context.Context, repo store.Tasks, c *store.Concept, tok *store.Token) error {
	lease, has, err := repo.GetTaskLease(ctx, c.ID)
	if err != nil || !has || lease.TokenID == tok.ID {
		return store.ErrLeaseHeld
	}
	return fmt.Errorf("%w: %s is held by %s until %s; the task tools write a claimed task, and a put writes it once it is free",
		store.ErrLeaseHeld, c.Path, lease.Holder, lease.LeaseUntil.UTC().Format(time.RFC3339))
}

// DeprecateConcept marks a concept deprecated in its own frontmatter, with an optional replacement,
// and stores that as a new version. ExpectVersion is checked as on PutConcept. Deprecating a concept
// that is deprecated already changes nothing (Changed false).
func (s *Service) DeprecateConcept(ctx context.Context, tok *store.Token, slug, conceptPath, supersededBy string, opts ...WriteOption) (*ConceptView, error) {
	v, _, err := s.deprecateConceptResult(ctx, tok, slug, conceptPath, supersededBy, opts...)
	if err != nil {
		return nil, err
	}
	return v, nil
}

// deprecateConceptResult is DeprecateConcept with the store's result beside the view: a write the store committed
// is known by that result when the view read after it fails, never by a later read (DeprecateMany counts by it).
func (s *Service) deprecateConceptResult(ctx context.Context, tok *store.Token, slug, conceptPath, supersededBy string, opts ...WriteOption) (*ConceptView, store.UpsertConceptResult, error) {
	var res store.UpsertConceptResult
	if o := writeOpts(opts); o.versionChecked && o.expectedVersion < 1 {
		// "Must not exist" on a deprecation is a contradiction: the concept is
		// what is being deprecated.
		return nil, res, fmt.Errorf("%w: %d; a deprecation needs a stored version, 1 or more", ErrInvalidVersion, o.expectedVersion)
	}
	// The path is normalized once — by the read, and by the write over what the read was asked: each takes one
	// suffix off. Normalized here first, the key `dir/two.md`, asked as its file's name `dir/two.md.md`, was read and
	// written as `dir/two`. p names the key in the one error below.
	p := NormalizePath(conceptPath)
	if supersededBy != "" {
		supersededBy = "/" + strings.Trim(supersededBy, "/")
		if !strings.HasSuffix(supersededBy, ".md") {
			supersededBy += ".md"
		}
	}
	c, err := s.GetConcept(ctx, tok, slug, conceptPath)
	if err != nil {
		return nil, res, err
	}
	// A Task is never deprecated, by path either: its status is the task tools' to write, as the
	// filter form says.
	if c.Type == okf.TaskType {
		return nil, res, fmt.Errorf("%w: a task's status is the task tools' to write", errInvalidDeprecate)
	}
	content, err := setFrontmatterKeys(c.Content, map[string]string{"status": "deprecated", "superseded_by": supersededBy})
	if err != nil {
		return nil, res, fmt.Errorf("deprecate %s: %w", p, err)
	}
	v, _, res, err := s.putConceptResult(ctx, tok, slug, conceptPath, content, append(orExpected(opts, c.Version), auditAs(store.ActionConceptDeprecate, nil))...)
	return v, res, err
}
