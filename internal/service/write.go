package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	b, row, res, err := s.writeConcept(ctx, tok, slug, p, c, o)
	if err != nil {
		return nil, false, res, err
	}
	v, created, err := s.written(ctx, b, row, res)
	return v, created, res, err
}

// writeAttempts bounds the optimistic write: a pre-read that went stale is read
// again and decided again this many times, then it answers the conflict.
const writeAttempts = 4

// writeConcept is a concept write on the store: a read, the decisions on what it saw, and ONE request —
// the concept, its chunks, its links and the audit row, the request's last entry —
// so everything here lands together or not at all.
//
// The read is not locked. It holds because the write carries the version it saw: two writers that read
// the same version cannot both pass, and a stale answer comes back as a conflict, answered with a new
// pre-read (writeAttempts) unless the caller's write is a checked one.
//
// The bundle is a stored one or a draft the request creates: a refused write leaves no empty bundle behind.
func (s *Service) writeConcept(ctx context.Context, tok *store.Token, slug, p string, c *okf.Concept, o writeOptions) (*store.Bundle, *store.Concept, store.UpsertConceptResult, error) {
	var res store.UpsertConceptResult
	b, known, knownNow, err := s.writeBundle(ctx, tok, slug, o)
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
	var row, stored *store.Concept
	var behind []store.UnderTask
	task, err := s.entryTask(ctx, b, c)
	if err != nil {
		return nil, nil, res, err
	}
	for range writeAttempts {
		c, row, stored, err = s.decideConcept(ctx, tok, b, p, c, o, known, knownNow)
		known, knownNow = nil, false
		if err != nil {
			return nil, nil, res, err
		}
		if behind, err = s.standsBehind(ctx, stored, task); err != nil {
			return nil, nil, res, err
		}
		res, err = s.repo.UpsertConceptIn(ctx, row, b, tok.Name, storeWrite(tok, &o, c, stored, task, behind, bundleManifest(b)))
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

// entryTask is the task a write hangs under (store.WriteOptions.UnderTask): the file names one in
// x-capsa-task and a Task of the bundle stands at that path. The task's journal is then its holder's
// to change, as the task is. A value that names no stored Task is a dangling target: the write is an
// ordinary one, and the relink pass makes the edge when the task is written.
func (s *Service) entryTask(ctx context.Context, b *store.Bundle, c *okf.Concept) (*store.Concept, error) {
	p, named := c.EntryTask()
	if !named || fresh(b) {
		return nil, nil // nothing stands in a bundle the write creates
	}
	task, err := s.repo.GetConceptOf(ctx, b, p)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("put concept: %w", err)
	}
	if task == nil || task.Type != okf.TaskType {
		return nil, nil // a dangling target: no Task of the bundle stands there
	}
	return task, nil
}

// standsBehind is the tasks the concept a write overwrites stands behind today (store.TasksBehind),
// less the one its new file names — entryTask: the write hangs under both. A new path stands behind
// none, and no request is sent for it.
func (s *Service) standsBehind(ctx context.Context, stored, task *store.Concept) ([]store.UnderTask, error) {
	if stored == nil {
		return nil, nil
	}
	behind, err := s.repo.TasksBehind(ctx, []int64{stored.ID})
	if err != nil {
		return nil, fmt.Errorf("put concept: %w", err)
	}
	var named *store.UnderTask
	if task != nil {
		named = &store.UnderTask{ConceptID: task.ID, Path: task.Path}
	}
	return behindTasks(behind[stored.ID], named), nil
}

// behindTasks is the tasks a stored concept stands behind, less the one its new file names: a write
// asks each task once.
func behindTasks(behind []store.UnderTask, named *store.UnderTask) []store.UnderTask {
	if named == nil {
		return behind
	}
	return slices.DeleteFunc(behind, func(t store.UnderTask) bool { return t.ConceptID == named.ConceptID })
}

// writeBundle is the bundle a write goes into, and what the caller read of the path: the bundle and
// the read it hands (o.resolved), else the bundle looked up for a write.
func (s *Service) writeBundle(ctx context.Context, tok *store.Token, slug string, o writeOptions) (b *store.Bundle, known *store.Concept, knownNow bool, err error) {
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
// Under a task (entryTask, standsBehind) the lease sits on the task that
// refused, and the store's answer names it: the task, the holder and the end.
func (s *Service) writeAnswer(ctx context.Context, tok *store.Token, stored *store.Concept, err error) error {
	held, named := errors.AsType[*store.LeaseHeldError](err)
	switch {
	case named && held.Path != "":
		return fmt.Errorf("%w: %s is held by %s until %s; the holder changes the task's journal, and any token writes it once the task is free",
			store.ErrLeaseHeld, held.Path, held.Holder, held.Until.UTC().Format(time.RFC3339))
	case errors.Is(err, store.ErrLeaseHeld):
		return s.leaseHeldOn(ctx, stored, tok)
	case errors.Is(err, store.ErrVersionConflict):
		// The write's own answer, worded already: a prefix would bury the conflict.
		return err
	default:
		return fmt.Errorf("put concept: %w", err)
	}
}

// storedBundleOf is the bundle as stored: one the write itself created is a
// draft no request knows the id of, so it is read again.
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
// it: the type rule, the trust rule. It answers the concept to store, the row to
// write and what the write met. What the caller read a moment ago (known, when knownNow) is the read.
func (s *Service) decideConcept(ctx context.Context, tok *store.Token, b *store.Bundle, p string, c *okf.Concept, o writeOptions, known *store.Concept, knownNow bool) (next *okf.Concept, row, stored *store.Concept, err error) {
	stored, err = s.metConcept(ctx, b, p, known, knownNow)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := mayVerify(tok, stored, c); err != nil {
		return nil, nil, nil, err
	}
	c, row, err = s.rowToWrite(tok, b, p, c, stored)
	if err != nil {
		return nil, nil, nil, err
	}
	return c, row, stored, nil
}

// metConcept is what a write meets — the concept it overwrites, nil for a new path — read now, or
// the caller's read when known.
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

// rowToWrite is the concept to store and its row, under the generation rule of PutConcept.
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
		// capsa authors this generation: the file is read again with its stamp.
		if c, err = parse(p, content); err != nil {
			return nil, nil, fmt.Errorf("stamp generation: %w", err)
		}
		row = s.conceptRow(b.ID, c)
	}
	return c, row, nil
}

// storeWrite is the repository's view of the write: the caller's options,
// what the write replaces in the same request, the tasks it hangs under —
// the one its file names and the ones the stored concept stands behind — and
// the audit row. The detail carries identifiers only.
func storeWrite(tok *store.Token, o *writeOptions, c *okf.Concept, stored, task *store.Concept, behind []store.UnderTask, m okf.Manifest) store.WriteOptions {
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
		setLeaseRule(&so, o, tok)
	}
	if task != nil || len(behind) > 0 {
		// An entry's write hangs under its task, under the lease rule of a put of that task — and under
		// every task the stored concept stands behind: a journal is its holder's to change.
		if task != nil {
			so.UnderTask = &store.UnderTask{ConceptID: task.ID, Path: task.Path}
		}
		so.BehindTasks = behind
		setLeaseRule(&so, o, tok)
	}
	return so
}

// setLeaseRule is the lease rule of a write that a task's lease decides: the caller's when it named one —
// a transition, or the janitor; any live lease for a caller with no token; else the token's own.
func setLeaseRule(so *store.WriteOptions, o *writeOptions, tok *store.Token) {
	switch {
	case o.exceptLeaseOf != "", o.anyLeaseRefuses:
	case tok.ID == "":
		so.AnyLeaseRefuses = true
	default:
		so.ExceptLeaseOf = tok.ID
	}
}

// written is what comes after a write committed: a write that created the path links the concepts
// that linked to it while it was missing (a failure there is a warning), and the concept is indexed
// when it changed.
func (s *Service) written(ctx context.Context, b *store.Bundle, row *store.Concept, res store.UpsertConceptResult) (*ConceptView, bool, error) {
	if res.Created {
		m := bundleManifest(b)
		if _, err := s.repo.RelinkBundle(ctx, b.Slug, row.Path, func(src store.RelinkSource) ([]store.LinkInput, error) {
			return linksOfStored(src, m)
		}); err != nil {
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

// oneLine keeps a value of the request on one line of the log: a line break in a path or in an
// error's text would forge a line of the log. The two strings.ReplaceAll is the shape CodeQL's
// go/log-injection reads as a sanitizer (looked up 2026-12-07).
func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	return strings.ReplaceAll(s, "\n", " ")
}

// leaseHeldOn words a put refused because another token holds the lease of the task it writes: the
// holder and until when. When the lease moved on between the refusal and this read, the bare answer is the true one.
func (s *Service) leaseHeldOn(ctx context.Context, c *store.Concept, tok *store.Token) error {
	lease, has, err := s.repo.GetTaskLease(ctx, c.ID)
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
	if o := writeOpts(opts); o.versionChecked && o.expectedVersion < 1 {
		// "Must not exist" on a deprecation is a contradiction: the concept is
		// what is being deprecated.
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
