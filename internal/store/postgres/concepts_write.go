package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The concept write: one transaction. The concept's row is written by one statement that carries its guards — the
// version the write read, and the lease rule — then what hangs under it (the version, the chunks, the links, the
// tags, the near queue, the note of a handoff), and last the audit row; or none of it is. A write that changed
// nothing writes nothing but its row — and a task's addressee's column where the row's differs from its file's.
//
// A write whose statement found the concept moved on since its read — another writer got there first — is read
// again and sent again, a bounded number of times (writeRounds). So is a write that was the victim of a cycle of
// locks the server broke: nothing of it stands. The order of the locks is written at changeConcept.

// writeRounds bounds the read–write and the rounds of a transaction the server made the victim of a cycle: then
// the write answers the conflict it is, or the deadlock.
const writeRounds = 4

// untakenOrd is where a stored chunk waits while the new chunking picks its chunks: below any ordinal a chunker
// gives, so no two rows of one concept meet at one key.
const untakenOrd = -1 << 30

// foreignKeyViolation is the SQLSTATE of a row that names a parent gone meanwhile (23503).
const foreignKeyViolation = "23503"

// deadlockDetected is the SQLSTATE of the server breaking a cycle of locks (40P01): the transaction that was
// the victim wrote nothing.
const deadlockDetected = "40P01"

// errWriteAgain says the concept moved on between the write's read and its statement, and nothing was written.
var errWriteAgain = errors.New("the concept moved on since the read")

// race reports whether a failed statement met another writer and nothing was written: a concept another request
// made under the key meanwhile, a bundle gone between the read and the insert — or a cycle of locks the server
// broke, whose victim the statement was. The round is taken again. It reads the driver's error and the package's
// own alike: the create lane's insert answers the first, every other statement the second, by its code alone.
func race(err error) bool {
	var code, constraint string
	var pe *pgconn.PgError
	var own *Error
	switch {
	case errors.As(err, &pe):
		code, constraint = pe.Code, pe.ConstraintName
	case errors.As(err, &own):
		code, constraint = own.SQLState, own.Constraint
	default:
		return false
	}
	switch code {
	case deadlockDetected, foreignKeyViolation:
		return true
	case uniqueViolation:
		return constraint == "concepts_by_key"
	}
	return false
}

// transactAgain is transact for a transaction that can stand in a cycle with a write and writes nothing under a
// key — an adoption, a bundle's deletion: there the deadlock alone makes a race. The transaction is taken again,
// writeRounds times at most; then it answers the deadlock.
func (s *Store) transactAgain(ctx context.Context, write func(tx *sql.Tx) error) error {
	var err error
	for range writeRounds {
		if err = s.transact(ctx, write); !race(err) {
			return err
		}
	}
	return err
}

// UpsertConcept is upsertConceptIf with no condition: a new version, carrying the actor, when the content hash
// changed; nothing when it did not.
func (s *Store) UpsertConcept(ctx context.Context, c *store.Concept, actor string) (store.UpsertConceptResult, error) {
	return s.upsertConceptIf(ctx, c, actor, store.WriteOptions{})
}

// UpsertConceptIf is UpsertConcept under WriteOptions. The bundle must be stored: one nobody wrote into yet is
// UpsertConceptIn. An unknown bundle answers ErrNotFound.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (s *Store) upsertConceptIf(ctx context.Context, c *store.Concept, actor string, o store.WriteOptions) (store.UpsertConceptResult, error) {
	var slug string
	err := s.db.QueryRowContext(ctx, `SELECT slug FROM bundles WHERE id = $1`, c.BundleID).Scan(&slug)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return store.UpsertConceptResult{}, store.ErrNotFound
		}
		return store.UpsertConceptResult{}, fmt.Errorf("bundle slug: %w", mapErr(err))
	}
	return s.writeConcept(ctx, c, &store.Bundle{ID: c.BundleID, Slug: slug}, false, actor, o)
}

// UpsertConceptIn is upsertConceptIf into the bundle b, stored or not: when nothing stands under b's slug, the
// write makes the bundle itself, with b's id and metadata, and a refused write leaves no empty bundle behind. A
// bundle that another request made meanwhile under the same slug is the one written into.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (s *Store) UpsertConceptIn(ctx context.Context, c *store.Concept, b *store.Bundle, actor string, o store.WriteOptions) (store.UpsertConceptResult, error) {
	return s.writeConcept(ctx, c, b, b.CreatedAt.IsZero(), actor, o)
}

// UpsertConceptInSeq is UpsertConceptIn: on PostgreSQL a write is one awaited transaction, a sequence's first ones
// among them.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (s *Store) UpsertConceptInSeq(ctx context.Context, c *store.Concept, b *store.Bundle, actor string, o store.WriteOptions, _ ...store.SendOption) (store.UpsertConceptResult, error) {
	return s.writeConcept(ctx, c, b, true, actor, o)
}

//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (s *Store) writeConcept(ctx context.Context, c *store.Concept, b *store.Bundle, draft bool, actor string, o store.WriteOptions) (store.UpsertConceptResult, error) {
	text, err := handoffOf(&o, c, b)
	if err != nil {
		return store.UpsertConceptResult{}, err
	}
	var read int
	var last error
	for range writeRounds {
		res, at, err := s.writeOnce(ctx, c, b, draft, actor, o, text)
		if !errors.Is(err, errWriteAgain) && !race(err) {
			return res, err
		}
		// The concept moved on, or the server made the write the victim of a cycle: read again, and sent again.
		read, last = at, err
	}
	if race(last) {
		// The last round's error is the server's, not the concept's move: the write answers it.
		return store.UpsertConceptResult{}, last
	}
	return store.UpsertConceptResult{}, &store.VersionConflictError{Path: c.Path, Stored: read, Expected: o.ExpectedVersion}
}

// writeOnce is one read and one write of a concept. read is the version the read saw, for the conflict a write
// answers when every round moved on. handoff is the note the write leaves in the task's journal when it changes a
// stored task ("" when it carries none).
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (s *Store) writeOnce(ctx context.Context, c *store.Concept, b *store.Bundle, draft bool, actor string, o store.WriteOptions, handoff string) (res store.UpsertConceptResult, read int, err error) {
	var revived bool
	err = s.transact(ctx, func(tx *sql.Tx) error {
		res, read, revived, err = s.writeIn(ctx, tx, c, &b, draft, actor, o, handoff)
		return err
	})
	if err != nil {
		// A result is the store's answer when it stands without an error: a write the transaction did not commit —
		// refused in it, or failed at its commit — answers nothing beside the error, and whether it landed is
		// read of nothing else.
		res = store.UpsertConceptResult{}
	}
	if o.Audit != nil && !refusedWrite(err) {
		// A landed write wakes the feed's readers: its audit row is the row the feed gains. A refusal —
		// one of the store's answers of a write it refused in the transaction — wrote no row (the row is
		// rolled back with the transaction), and wakes nobody. Any other error — the connection failed at
		// the commit, or after it — is an outcome the store could not know: the write may have landed, and
		// the readers then read the truth and the truth alone.
		s.wakeFeed()
	}
	if err == nil && revived {
		s.broughtBack()
	}
	return res, read, err
}

// refusedWrite reports whether err is one of the store's refusals of a concept write: an error the store declares
// for a write it refused in the transaction. Nothing of such a write stands — its row is rolled back with the
// transaction — so the feed holds nothing new and a wake would send every reader down it for nothing. A failure
// of the connection, at the commit or after it, is none of these: the write may have landed.
func refusedWrite(err error) bool {
	return errors.Is(err, store.ErrVersionConflict) ||
		errors.Is(err, store.ErrLeaseHeld) ||
		errors.Is(err, store.ErrNotFound) ||
		errors.Is(err, store.ErrBadTaskAssign) ||
		errors.Is(err, store.ErrInvalidAsset) ||
		errors.Is(err, store.ErrListingMoved) ||
		errors.Is(err, store.ErrAssetNamed) ||
		errors.Is(err, store.ErrAssetMoved) ||
		errors.Is(err, store.ErrMoved)
}

// writeIn is one concept written in a transaction the caller owns — writeOnce's own, or a list's
// (UpsertConceptsIn). The bundle as it stands when the write returns is *bp: a draft is made by the first
// write of the transaction, and the next ones write into it. Everything else is as alone: the write's
// guards refuse it under the caller's roof, and nothing of it stands when a later write of the same
// transaction does. revived says the write made a concept in the trash live again: the caller acts on it
// once the transaction committed.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (s *Store) writeIn(ctx context.Context, tx *sql.Tx, c *store.Concept, bp **store.Bundle, draft bool, actor string, o store.WriteOptions, handoff string) (res store.UpsertConceptResult, read int, revived bool, err error) {
	b := *bp
	defer func() { *bp = b }()
	var bundleMade bool // this request's statement made the bundle's row: a draft nobody stored, inserted here
	if err := assetOf(&o, c); err != nil {
		return res, read, false, err
	}
	key := b.Slug + "/" + c.Path
	_, _, paths := linkRows(key, o.Links)
	d := conceptDataOf(c, paths)
	isTask := c.Type == okf.TaskType
	var rank *int64
	if isTask && c.Rank != nil {
		rank = c.Rank
	}
	// A task whose file carries its addressee in another form than one login on one line is refused before anything is read
	// or written: a list under x-capsa-assign would otherwise stand as a task addressed to nobody — the dead note the
	// addressee exists to end. A concept of another type carries none, whatever its file says.
	if isTask && c.AssigneeBad {
		return res, read, false, fmt.Errorf("upsert concept: %w: %s", store.ErrBadTaskAssign, c.Path)
	}
	assignee := ""
	if isTask {
		assignee = c.Assignee
	}
	var left *store.TaskNote
	// The registry's row of the base is held before anything of the concept is read and decided. A write that chose
	// the home before a move committed finds nothing under the key, and the version it asks for would read as a
	// conflict: it answers ErrMoved — which the caller sends again, into the database the registry names —, never a
	// conflict, which it would not.
	stands := !draft
	if draft {
		// The bundle may stand by now: another request's, under the slug.
		var id string
		err := tx.QueryRowContext(ctx, `SELECT id FROM bundles WHERE slug = $1`, b.Slug).Scan(&id)
		switch {
		case err == nil:
			b, stands = &store.Bundle{ID: id, Slug: b.Slug}, true
		case !errors.Is(err, sql.ErrNoRows):
			return res, read, false, fmt.Errorf("upsert concept: %w", mapErr(err))
		}
	}
	if stands {
		// The base stands: the write holds its registry's row to its end, and answers ErrMoved when a move took the base.
		if err := holdBase(ctx, tx, b.ID); err != nil {
			return res, read, false, fmt.Errorf("upsert concept: %w", err)
		}
	}
	{
		stored, chunks, err := readStored(ctx, tx, key)
		if err != nil {
			return res, read, false, fmt.Errorf("upsert concept: %w", err)
		}
		if handoff != "" && stored == nil {
			// A handoff goes with the write that changes a stored task: nothing under the key leaves none.
			return res, read, false, fmt.Errorf("upsert concept: the task of the handoff is not there: %w", store.ErrNotFound)
		}
		switch {
		case stored == nil && o.ExpectedVersion > 0:
			return res, read, false, &store.VersionConflictError{Path: c.Path, Expected: o.ExpectedVersion}
		case stored != nil && o.MustNotExist:
			return res, read, false, &store.VersionConflictError{Path: c.Path, Stored: stored.Version, MustNotExist: true}
		}
		var storedID int64
		if stored != nil {
			read, storedID = stored.Version, stored.ID
		}
		if o.Asset != nil {
			// A write decided under a listing's number is held to it before its lane is chosen: one that would send
			// no row answers the guard as the changed lane does.
			if err := holdListing(ctx, tx, o.Asset, storedID); err != nil {
				return res, read, false, fmt.Errorf("upsert concept: %w", err)
			}
		}
		var id int64
		switch {
		case stored == nil:
			// The create lane: nothing under the key, and a bundle to hang it in.
			made, bundle, inserted, err := createConcept(ctx, tx, c, b, stands, key, actor, o, d, isTask, rank, assignee, s.writeRule())
			if err != nil {
				return res, read, false, err
			}
			id, b, bundleMade = made, bundle, inserted
			if o.Asset != nil {
				if err := insertAsset(ctx, tx, id, o.Asset); err != nil {
					return res, read, false, fmt.Errorf("upsert concept: %w", err)
				}
			}
		case stored.ContentHash == c.ContentHash && o.ExpectedVersion > 0 && read < o.ExpectedVersion:
			return res, read, false, &store.VersionConflictError{Path: c.Path, Stored: read, Expected: o.ExpectedVersion}
		case stored.ContentHash == c.ContentHash && !stored.Trashed:
			// Unchanged, at or past the version the caller read: nothing is written but the row — and an asset of the
			// connection kind writes its row only where the row moved: set anew by its facts, a mark moved, a row
			// claimed. Every other write's row stands as it always did. A task's addressee's column follows its file.
			moved := true
			if o.Asset != nil {
				// The concept's row at the version read, before its file's row: a gone-write may hold it since
				// the read, and the mark would land under the write whose trash then takes the concept.
				if err := holdUnchanged(ctx, tx, stored.ID, read); err != nil {
					return res, read, false, fmt.Errorf("upsert concept: %w", err)
				}
				// A bring-back lands here too — a rival's write brought the file back under another hash, and the body is
				// this write's —: its guard is read before the row is, as in the changed lane.
				if err := goneStill(ctx, tx, o.Asset, stored.ID); err != nil {
					return res, read, false, fmt.Errorf("upsert concept: %w", err)
				}
				var err error
				if moved, err = renewAsset(ctx, tx, stored.ID, o.Asset); err != nil {
					return res, read, false, fmt.Errorf("upsert concept: %w", err)
				}
			}
			if isTask && stored.Assignee != assignee {
				if err := setAssignee(ctx, tx, c, stored, assignee, o); err != nil {
					return res, read, false, err
				}
			}
			if o.Audit != nil && (o.Asset == nil || o.Asset.Kind != store.AssetConnection || moved) {
				if err := auditRow(ctx, tx, *o.Audit, b, c.Path, writeDetail(o, false, false, read, c.ContentHash)); err != nil {
					return res, read, false, fmt.Errorf("upsert concept: %w", err)
				}
			}
			res = store.UpsertConceptResult{ID: stored.ID, Changed: false, Version: read}
			return res, read, false, nil
		case o.ExpectedVersion > 0 && read != o.ExpectedVersion:
			return res, read, false, &store.VersionConflictError{Path: c.Path, Stored: read, Expected: o.ExpectedVersion}
		case stored.Trashed && refusesTrashed(o):
			// The caller names the version of a concept it read, and it is the row's: the row is in the trash — a
			// concept that answers as an unknown one on every read — so the write is refused as over one that is not
			// there, and no lane below brings it back. A version that differs was the conflict above, as for a live
			// concept: the version is judged first, the trash under it.
			return res, read, false, &store.VersionConflictError{Path: c.Path, Expected: o.ExpectedVersion}
		case stored.Trashed && stored.ContentHash == c.ContentHash && o.Asset != nil && o.Asset.State == store.AssetGone:
			// A gone-write over a concept in the trash that holds the gone body already: another replica's deletion
			// landed whole. Answered as a write that changes nothing — no liveAgain, no row — so it is never brought
			// back only to be put away again; the pass's trash after it finds the concept gone and goes on.
			res = store.UpsertConceptResult{ID: stored.ID, Changed: false, Version: read}
			return res, read, false, nil
		case stored.Trashed && stored.ContentHash == c.ContentHash && o.Imported:
			// An import's write of what a concept in the trash holds leaves it there, answered as the gone-write
			// above is: no liveAgain, no version row, no row. The import chooses its ways from a read made before its
			// writes, and a delete that lands between the two is a decision an import does not undo in silence — the
			// write changes nothing, so it undoes nothing. A file that differs takes the changed lane below and
			// brings the concept back: a changed file wins.
			res = store.UpsertConceptResult{ID: stored.ID, Changed: false, Version: read, LeftTrashed: true}
			return res, read, false, nil
		case stored.Trashed && stored.ContentHash == c.ContentHash:
			// A write of what a concept in the trash holds makes it live again — the house rule of memory_store, of PUT
			// and of the restore; an import's write is the exception, the lane above, and a write whose caller named
			// the version never comes this far. The version grows, the chunks, the links and the near edges stand as
			// they were, and the row is written as of a changed write where its facts moved — a row gone comes back
			// pending — and marked elsewhere.
			if err := liveAgain(ctx, tx, stored, o); err != nil {
				return res, read, false, err
			}
			revived = true
			// The version it is brought back to has its row, as a changed write's does.
			if err := writeVersionRow(ctx, tx, stored.ID, stored.Version+1, actor, o.Imported, c); err != nil {
				return res, read, false, err
			}
			if o.Asset != nil {
				// The bring-back's guard stands here alike: a row another write set since the read is not revived over.
				if err := goneStill(ctx, tx, o.Asset, stored.ID); err != nil {
					return res, read, false, fmt.Errorf("upsert concept: %w", err)
				}
				// Brought back under a listing's number, the file is named by it: without the mark the row would be
				// asked as absent again, and trashed a moment after it was made live.
				if _, err := renewAsset(ctx, tx, stored.ID, o.Asset); err != nil {
					return res, read, false, fmt.Errorf("upsert concept: %w", err)
				}
			}
			id = stored.ID
		default:
			if err := changeConcept(ctx, tx, c, stored, chunks, b.Slug, key, actor, o, d, isTask, rank, assignee, s.writeRule()); err != nil {
				return res, read, false, err
			}
			id = stored.ID
			if o.Asset != nil {
				// Under a listing's number, the row is read again once the concept's row is held: a live write's mark
				// may have landed since holdListing's read, and the upsert would keep it and set the row gone.
				if err := namedSince(ctx, tx, o.Asset, id); err != nil {
					return res, read, false, fmt.Errorf("upsert concept: %w", err)
				}
				if err := goneStill(ctx, tx, o.Asset, id); err != nil {
					return res, read, false, fmt.Errorf("upsert concept: %w", err)
				}
				if err := upsertAsset(ctx, tx, id, o.Asset); err != nil {
					return res, read, false, fmt.Errorf("upsert concept: %w", err)
				}
			}
			if handoff != "" {
				// After the version, before the audit row: the write's guards are the note's.
				note, err := addHandoff(ctx, tx, id, o.Audit.TokenID, handoff)
				if err != nil {
					return res, read, false, fmt.Errorf("upsert concept: %w", err)
				}
				left = note
			}
		}
		created, version := stored == nil, 1
		if stored != nil {
			version = stored.Version + 1
		}
		if o.Audit != nil {
			if err := auditRow(ctx, tx, *o.Audit, b, c.Path, writeDetail(o, created, true, version, c.ContentHash)); err != nil {
				return res, read, false, fmt.Errorf("upsert concept: %w", err)
			}
		}
		res = store.UpsertConceptResult{ID: id, Changed: true, Version: version, Created: created, Note: left, BundleCreated: bundleMade}
	}
	return res, read, revived, nil
}

// UpsertConceptsIn is UpsertConceptIn for a list: every concept with what hangs under it and its own audit
// row, in ONE transaction — everything lands or nothing does. Each concept is under the options of its own
// write, as it would be alone, and one refused refuses the list with that concept's answer. A round a
// single write takes again — a concept that moved on under an unchecked write, a cycle of locks the server
// broke — is taken by the whole list or not at all; a checked write that conflicts is the list's answer. A
// base the request itself makes is made by the request, once: a refused list leaves no empty base behind.
func (s *Store) UpsertConceptsIn(ctx context.Context, ws []store.ConceptWrite, b *store.Bundle, actor string) (res []store.UpsertConceptResult, refused int, err error) {
	draft := b.CreatedAt.IsZero()
	texts, audited := make([]string, len(ws)), false
	for i := range ws {
		handoff, err := handoffOf(&ws[i].Options, ws[i].Concept, b)
		if err != nil {
			return nil, i, err
		}
		texts[i], audited = handoff, audited || ws[i].Options.Audit != nil
	}
	wake := func() {
		// The list's wake is its own, and every audited outcome tells the feed; the refusal's rule is the
		// single write's (writeOnce), and the list is not held to it here.
		if audited {
			s.wakeFeed()
		}
	}
	var moved, read int
	var last error
	for range writeRounds {
		res, at, saw, err := s.writeListOnce(ctx, ws, b, draft, actor, texts)
		if err == nil {
			wake()
			return res, -1, nil
		}
		if !errors.Is(err, errWriteAgain) && !race(err) {
			wake()
			return nil, at, err // the list's answer: a conflict, a lease, a failure — never a round again
		}
		moved, read, last = at, saw, err
	}
	wake()
	if moved < 0 || race(last) {
		// The last round's error is the server's, not a concept's move: the write answers it.
		return nil, moved, last
	}
	return nil, moved, &store.VersionConflictError{Path: ws[moved].Concept.Path, Stored: read, Expected: ws[moved].Options.ExpectedVersion}
}

// writeListOnce is one round of a list: every concept written in one transaction. at is the place in the list
// of the write that answered the error (−1 when none did: the commit's own failure) and saw the version its
// read met, for the conflict the list answers when every round moved on.
func (s *Store) writeListOnce(ctx context.Context, ws []store.ConceptWrite, b *store.Bundle, draft bool, actor string, texts []string) (res []store.UpsertConceptResult, at, saw int, err error) {
	res, at = make([]store.UpsertConceptResult, len(ws)), -1
	var revived bool
	err = s.transact(ctx, func(tx *sql.Tx) error {
		for i := range ws {
			r, read, back, err := s.writeIn(ctx, tx, ws[i].Concept, &b, draft, actor, ws[i].Options, texts[i])
			res[i], revived = r, revived || back
			if err != nil {
				at, saw = i, read
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil && revived {
		s.broughtBack()
	}
	if err == nil {
		// One request made the bundle when any of its writes inserted the row: the answer is the list's, on every item.
		made := false
		for i := range res {
			made = made || res[i].BundleCreated
		}
		for i := range res {
			res[i].BundleCreated = made
		}
	}
	return res, at, saw, err
}

// createConcept is the create lane: the bundle — made by this write when b is a draft, the caller's when it
// stands — and the concept under the key, with what hangs under it. It answers the concept's id and the bundle as
// it stands.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func createConcept(ctx context.Context, tx *sql.Tx, c *store.Concept, b *store.Bundle, stands bool, key, actor string, o store.WriteOptions, d conceptData, isTask bool, rank *int64, assignee string, norm normRule) (id int64, made *store.Bundle, inserted bool, err error) {
	if !stands {
		// The bundle is stored as a draft is made: its id when it names one, a fresh one when it names none — two
		// bundles cannot share an empty one — and the defaults of an empty version and empty settings.
		draft := store.DraftBundle(b.Slug, b.Title, b.Description, b.OKFVersion, b.Settings)
		if b.ID != "" {
			draft.ID = b.ID
		}
		raw, err := dataOf(draft).raw()
		if err != nil {
			return 0, nil, false, fmt.Errorf("upsert concept: %w", err)
		}
		var bid string
		err = tx.QueryRowContext(ctx, `INSERT INTO bundles (id, slug, data, created_at, updated_at)
			VALUES ($1, $2, $3::jsonb, now(), now()) ON CONFLICT (slug) DO NOTHING RETURNING id`, draft.ID, draft.Slug, raw).Scan(&bid)
		switch {
		case err == nil:
			b, inserted = &store.Bundle{ID: bid, Slug: b.Slug}, true // this request's statement made the row
		case errors.Is(err, sql.ErrNoRows):
			// Made by another request between the lookup and the insert: theirs is written into.
			if err := tx.QueryRowContext(ctx, `SELECT id FROM bundles WHERE slug = $1`, b.Slug).Scan(&bid); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return 0, nil, false, errWriteAgain
				}
				return 0, nil, false, fmt.Errorf("upsert concept: %w", mapErr(err))
			}
			b = &store.Bundle{ID: bid, Slug: b.Slug}
		default:
			return 0, nil, false, fmt.Errorf("upsert concept: %w", mapErr(err))
		}
	} else {
		var there bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM bundles WHERE id = $1)`, b.ID).Scan(&there); err != nil {
			return 0, nil, false, fmt.Errorf("upsert concept: %w", mapErr(err))
		}
		if !there {
			return 0, nil, false, store.ErrNotFound // the bundle is gone
		}
	}
	d.CreatedBy = actor
	raw, err := d.raw()
	if err != nil {
		return 0, nil, false, fmt.Errorf("upsert concept: %w", err)
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO concepts (bundle_id, path, key, type, status, version, content_hash, rank, assignee, near_queued, data, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, 1, $6, CASE WHEN $7 THEN COALESCE($8::bigint, floor(extract(epoch FROM now()) * 1000)::bigint) END,
			CASE WHEN $7 THEN NULLIF($10, '') END, $3, $9::jsonb, now(), now())
		RETURNING id`, b.ID, c.Path, key, c.Type, c.Status, c.ContentHash, isTask, rank, raw, assignee).Scan(&id)
	if err != nil {
		if race(err) {
			return 0, nil, false, errWriteAgain
		}
		return 0, nil, false, fmt.Errorf("upsert concept: %w", mapErr(err))
	}
	if err := writeChunks(ctx, tx, id, key, c.Title, o.Chunks, norm); err != nil {
		return 0, nil, false, fmt.Errorf("upsert concept: %w", err)
	}
	if err := writeUnder(ctx, tx, id, b.Slug, 1, actor, o, c); err != nil {
		return 0, nil, false, err
	}
	return id, b, inserted, nil
}

// changeConcept is the changed lane: the concept's row under its guards — the version the write read and the lease
// rule — the near edges of both ends dropped and their ends queued again, the chunks, and what hangs under the
// concept written anew. A concept that moved on since the read answers errWriteAgain; one everything else passed and
// the lease rule refused answers ErrLeaseHeld; one put in the trash since the read answers, under RefusesTrashed, the
// conflict of a concept that is not there.
//
// The order of the locks is this function's: the concept's row first, then what hangs under it — the concepts whose
// near edge reaches it, the chunks, the links' targets and the tags, each under FOR KEY SHARE. An adoption takes
// every concept's row and then the chunk rows (adoptModel): the same way, a concept's row before its chunks. A
// bundle's deletion takes its concepts' rows one by one (DeleteBundle), and every row of an adoption against a
// write's few is another order: there a write holding its own row and waiting for a row the other took, while the
// other waits for that row, stands in a cycle. An order would cost a statement on every write; the server breaks
// the cycle (40P01) and the transaction that was the victim takes the round again (race, transactAgain).
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func changeConcept(ctx context.Context, tx *sql.Tx, c, stored *store.Concept, chunks []chunkRow, slug, key, actor string, o store.WriteOptions, d conceptData, isTask bool, rank *int64, assignee string, norm normRule) error {
	d.CreatedBy = stored.CreatedBy
	raw, err := d.raw()
	if err != nil {
		return fmt.Errorf("upsert concept: %w", err)
	}
	// A task whose file names no rank keeps the stored one, and takes its created_at when it has none. A concept of
	// another type carries no rank, whatever it carried as a task.
	// The addressee follows the file: named, it is the task's; named empty, the task is addressed to nobody from now on.
	args := []any{c.Type, c.Status, c.ContentHash, stored.Version + 1, key, raw, isTask, rank, stored.CreatedAt.UnixMilli(), stored.ID, stored.Version, assignee}
	// A changed write of a path in the trash makes the concept live again: the column is cleared with the rest —
	// except for a write whose caller named the version: a delete that lands after the read keeps the version, so
	// the statement asks that the concept stand live as the read saw it, and a row in the trash answers below.
	query := `UPDATE concepts SET type = $1, status = $2, content_hash = $3, version = $4, near_queued = $5, updated_at = now(), data = $6::jsonb,
		deleted_at = NULL,
		rank = CASE WHEN NOT $7 THEN NULL WHEN $8::bigint IS NOT NULL THEN $8::bigint ELSE COALESCE(rank, $9::bigint) END,
		assignee = CASE WHEN NOT $7 THEN NULL ELSE NULLIF($12, '') END
		WHERE id = $10 AND version = $11`
	rule, token, guarded := leaseRule(o, len(args)+1)
	why := []any{stored.ID}
	if guarded {
		if token != nil {
			args, why = append(args, token), append(why, token)
		}
		//nolint:gosec // G202: the statement is the package's own text; a value travels as a parameter
		query += ` AND ` + rule
	}
	if refusesTrashed(o) {
		query += ` AND deleted_at IS NULL`
	}
	written, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("upsert concept: %w", mapErr(err))
	}
	if n, err := written.RowsAffected(); err != nil || n == 0 {
		// Nothing was written: the concept moved on since the read, the lease rule refused the write, or a delete
		// put it in the trash meanwhile. The rule is written again at its place in the diagnostic: its parameter is
		// the diagnostic's second.
		var version int
		var passes, trashed bool
		diagnostic, _, _ := leaseRule(o, 2)
		err := tx.QueryRowContext(ctx, `SELECT version, `+diagnostic+`, deleted_at IS NOT NULL FROM concepts WHERE id = $1`, why...).Scan(&version, &passes, &trashed)
		switch {
		case errors.Is(err, sql.ErrNoRows) && o.ExpectedVersion > 0:
			return &store.VersionConflictError{Path: c.Path, Expected: o.ExpectedVersion}
		case errors.Is(err, sql.ErrNoRows), err == nil && version != stored.Version:
			return errWriteAgain
		case err != nil:
			return fmt.Errorf("upsert concept: %w", mapErr(err))
		case !passes:
			return store.ErrLeaseHeld
		case trashed && refusesTrashed(o):
			return &store.VersionConflictError{Path: c.Path, Expected: o.ExpectedVersion}
		}
		return errWriteAgain
	}
	// The near edges go, out and in: their scores stood on vectors that may be gone. This concept waits for the
	// near pass again, and so does every concept whose edge reached it.
	// Each of them waits under its own key: that is what the page of the waiting reads.
	if _, err := tx.ExecContext(ctx, `UPDATE concepts SET near_queued = key WHERE id IN (SELECT src_id FROM near_edges WHERE dst_id = $1)`, stored.ID); err != nil {
		return fmt.Errorf("upsert concept: %w", mapErr(err))
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM near_edges WHERE src_id = $1 OR dst_id = $1`, stored.ID); err != nil {
		return fmt.Errorf("upsert concept: %w", mapErr(err))
	}
	if err := replaceChunks(ctx, tx, stored.ID, key, c.Title, o.Chunks, chunks, norm); err != nil {
		return fmt.Errorf("upsert concept: %w", err)
	}
	return writeUnder(ctx, tx, stored.ID, slug, stored.Version+1, actor, o, c)
}

// setAssignee writes the addressee's column of a task whose write changed nothing else — the content is the
// stored one — where the row's differs from its file's: a task stored before the column was filled takes its
// addressee from a write of its file. The statement stands where a changed write's does, under the version the
// write read and the lease rule: a lease of another token refuses it as it refuses that one. No version is made.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func setAssignee(ctx context.Context, tx *sql.Tx, c, stored *store.Concept, assignee string, o store.WriteOptions) error {
	args := []any{assignee, stored.ID, stored.Version}
	query := `UPDATE concepts SET assignee = NULLIF($1, '') WHERE id = $2 AND version = $3`
	rule, token, guarded := leaseRule(o, len(args)+1)
	why := []any{stored.ID}
	if guarded {
		if token != nil {
			args, why = append(args, token), append(why, token)
		}
		//nolint:gosec // G202: the statement is the package's own text; a value travels as a parameter
		query += ` AND ` + rule
	}
	written, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("upsert concept: %w", mapErr(err))
	}
	if n, err := written.RowsAffected(); err != nil || n == 0 {
		// Nothing was written: the concept moved on since the read, or the lease rule refused the write.
		var version int
		var passes bool
		diagnostic, _, _ := leaseRule(o, 2)
		err := tx.QueryRowContext(ctx, `SELECT version, `+diagnostic+` FROM concepts WHERE id = $1`, why...).Scan(&version, &passes)
		switch {
		case errors.Is(err, sql.ErrNoRows) && o.ExpectedVersion > 0:
			return &store.VersionConflictError{Path: c.Path, Expected: o.ExpectedVersion}
		case errors.Is(err, sql.ErrNoRows), err == nil && version != stored.Version:
			return errWriteAgain
		case err != nil:
			return fmt.Errorf("upsert concept: %w", mapErr(err))
		case !passes:
			return store.ErrLeaseHeld
		}
		return errWriteAgain
	}
	return nil
}

// writeUnder is what hangs under a concept the write made: its links and tags, and its version.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func writeUnder(ctx context.Context, tx *sql.Tx, id int64, slug string, version int, actor string, o store.WriteOptions, c *store.Concept) error {
	if err := writeLinks(ctx, tx, id, slug, o.Links); err != nil {
		return fmt.Errorf("upsert concept: %w", err)
	}
	if err := writeTags(ctx, tx, id, c.Tags); err != nil {
		return fmt.Errorf("upsert concept: %w", err)
	}
	return writeVersionRow(ctx, tx, id, version, actor, o.Imported, c)
}

// writeVersionRow is the concept's version as a row: its content and hash under a number, the actor that made it and
// whether an import wrote it. Every write that moves a concept to a version writes the row — a version the concept
// stands at with no row of its own is read as one it never had, and the retention keeps none of a concept whose
// newest row stands below its version.
func writeVersionRow(ctx context.Context, tx *sql.Tx, id int64, version int, actor string, imported bool, c *store.Concept) error {
	data, err := json.Marshal(versionData{Content: c.Content, ContentHash: c.ContentHash}) //nolint:errchkjson // strings
	if err != nil {
		return fmt.Errorf("upsert concept: %w", err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO versions (concept_id, version, actor, imported, data, created_at)
		VALUES ($1, $2, $3, $4, $5::jsonb, now())`, id, version, actor, imported, data)
	if err != nil {
		return fmt.Errorf("upsert concept: %w", mapErr(err))
	}
	return nil
}

// leaseRule is the SQL condition that lets a changed write through under the options, on the server's clock: no
// rule says true; AnyLeaseRefuses — a live lease refuses the write, whoever holds it; ExceptLeaseOf — another
// token's lease refuses it, ran out or not. token is the rule's parameter (n its number), nil when it has none;
// guarded is false when the write carries no rule.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func leaseRule(o store.WriteOptions, n int) (rule string, token any, guarded bool) {
	switch {
	case o.AnyLeaseRefuses:
		return `(lease_token IS NULL OR lease_until <= now())`, nil, true
	case o.ExceptLeaseOf != "":
		return `(lease_token IS NULL OR lease_token = $` + strconv.Itoa(n) + `)`, o.ExceptLeaseOf, true
	}
	return `true`, nil, false
}

// refusesTrashed says the write names the version its caller read and meets a concept in the trash as one that is
// not there (WriteOptions.RefusesTrashed): judged where the lanes are chosen, once the version is — a version that
// differs is the conflict a live concept answers — and asked again by the statement when a delete lands between the
// read and it: the trash keeps the version, so the statement's guard on the version alone would let the write through.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func refusesTrashed(o store.WriteOptions) bool {
	return o.RefusesTrashed && o.ExpectedVersion > 0
}

// writeDetail is the audit row's detail of a concept write: what the write did — created, changed, at which version,
// the content hash — beside the extras the caller sent.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func writeDetail(o store.WriteOptions, created, changed bool, version int, hash string) map[string]any {
	d := make(map[string]any, 5)
	if o.Audit != nil {
		maps.Copy(d, o.Audit.Extra)
	}
	d["created"], d[detailChanged], d["version"], d["hash"] = created, changed, version, hash
	return d
}

// versionData is what a version's data holds: the content as it was written.
type versionData struct {
	Content     string `json:"content"`
	ContentHash string `json:"content_hash"`
}

// chunkRow is a stored chunk as the write's read sees it: its ordinal, its heading and its text. No vector crosses.
type chunkRow struct {
	ord           int
	heading, text string
}

// readStored reads the concept under the key with its chunks, in the trash or live: a write reads what stands,
// and a path in the trash becomes live again. A concept that is not there is nil, not an error.
func readStored(ctx context.Context, q querier, key string) (*store.Concept, []chunkRow, error) {
	c, _, _, err := storedUnderKey(ctx, q, key)
	if err != nil || c == nil {
		return nil, nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT ord, text, data->>'heading' FROM chunks WHERE concept_id = $1 ORDER BY ord`, c.ID)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	var chunks []chunkRow
	for rows.Next() {
		var k chunkRow
		if err := rows.Scan(&k.ord, &k.text, &k.heading); err != nil {
			return nil, nil, mapErr(err)
		}
		chunks = append(chunks, k)
	}
	return c, chunks, mapErr(rows.Err())
}

// queuedOf is a pending chunk's place in the indexer's page: the concept's key, a space, and the ordinal in six
// digits — the concepts by their key, a concept's chunks by their ordinal.
func queuedOf(key string, ord int) string { return fmt.Sprintf("%s %06d", key, ord) }

// writeChunks stores chunks as new pending ones: no vector, a place in the indexer's page, and its text_norm with
// the rule it was made by only under the word search's normalisation (normColumns, fts_norm.go) — the concept's
// title among the words of the first chunk alone.
func writeChunks(ctx context.Context, tx *sql.Tx, id int64, key, title string, rows []store.ChunkInput, norm normRule) error {
	if len(rows) == 0 {
		return nil
	}
	ords, texts, queued, headings := make([]int, len(rows)), make([]string, len(rows)), make([]string, len(rows)), make([]string, len(rows))
	norms, rules := make([]*string, len(rows)), make([]int16, len(rows))
	for i, ch := range rows {
		ords[i], texts[i], headings[i], queued[i] = ch.Ord, ch.Text, ch.Heading, queuedOf(key, ch.Ord)
		norms[i], rules[i] = normColumns(norm, title, ch.Heading, ch.Text, ch.Ord)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO chunks (concept_id, ord, text, text_norm, norm_rule, pending, queued, data)
		SELECT $1, x.ord, x.text, x.norm, x.rule, true, x.queued, jsonb_build_object('heading', x.heading)
		FROM unnest($2::int[], $3::text[], $4::text[], $5::text[], $6::text[], $7::int2[]) AS x(ord, text, queued, heading, norm, rule)`,
		id, ords, texts, queued, headings, norms, rules)
	return mapErr(err)
}

// chunkTake is a row of the new chunking that takes a stored chunk: from is the chunk's ordinal, to the row's.
type chunkTake struct{ from, to int }

// replaceChunks is a changed write's chunks. A row on the ordinal of a stored chunk, with its heading and its text,
// stays as it stands. Another row with a stored twin takes that chunk: the chunk keeps its vector, its model and its
// flag, and takes the row's ordinal — and, while it is pending, its place in the indexer's page. A row without one
// is a new pending chunk. When the new chunking is the stored one, no statement is sent.
func replaceChunks(ctx context.Context, tx *sql.Tx, id int64, key, title string, rows []store.ChunkInput, stored []chunkRow, norm normRule) error {
	byOrd := make(map[int]chunkRow, len(stored))
	for _, k := range stored {
		byOrd[k.ord] = k
	}
	stays := make(map[int]bool, len(rows))
	for _, ch := range rows {
		if k, ok := byOrd[ch.Ord]; ok && k.heading == ch.Heading && k.text == ch.Text {
			stays[ch.Ord] = true
		}
	}
	var untaken []int
	for _, k := range stored {
		if !stays[k.ord] {
			untaken = append(untaken, k.ord)
		}
	}
	taken := make(map[int]bool, len(untaken))
	var take []chunkTake
	var fresh []store.ChunkInput
	// titled is the chunks the title enters or leaves: a first chunk that stays, and a chunk taken to or from the
	// first ordinal — at the ordinal it takes.
	var titled []chunkRow
	for _, ch := range rows {
		if stays[ch.Ord] {
			if ch.Ord == firstChunkOrd {
				titled = append(titled, chunkRow{ord: ch.Ord, heading: ch.Heading, text: ch.Text})
			}
			continue
		}
		from := -1
		for _, k := range stored { // stored is in ordinal order: the first twin is the lowest
			if !stays[k.ord] && !taken[k.ord] && k.heading == ch.Heading && k.text == ch.Text {
				from = k.ord
				break
			}
		}
		if from < 0 {
			fresh = append(fresh, ch)
			continue
		}
		taken[from] = true
		take = append(take, chunkTake{from: from, to: ch.Ord})
		if from == firstChunkOrd || ch.Ord == firstChunkOrd {
			titled = append(titled, chunkRow{ord: ch.Ord, heading: ch.Heading, text: ch.Text})
		}
	}
	if len(untaken) == 0 && len(fresh) == 0 {
		// The chunking as it stands: a first chunk that stays may still take a title changed by this write.
		return retitleFirst(ctx, tx, id, title, titled, norm)
	}
	// The title is among the words of the first chunk alone: titled is made again for the title as this write holds it
	// and the ordinal each takes (retitleFirst). A first chunk the rows do not keep waits below the ordinals, as
	// every chunk no row keeps does.
	// Every stored chunk no row keeps waits below the ordinals, so a new ordinal meets no old key.
	if _, err := tx.ExecContext(ctx, `UPDATE chunks SET ord = $2 - ord WHERE concept_id = $1 AND ord = ANY($3::int[])`, id, untakenOrd, untaken); err != nil {
		return mapErr(err)
	}
	if len(take) > 0 {
		marks, ords, queued := make([]int, len(take)), make([]int, len(take)), make([]string, len(take))
		for i, t := range take {
			marks[i], ords[i], queued[i] = untakenOrd-t.from, t.to, queuedOf(key, t.to)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE chunks k SET ord = x.ord, queued = CASE WHEN k.pending THEN x.queued ELSE k.queued END
			FROM unnest($2::int[], $3::int[], $4::text[]) AS x(mark, ord, queued)
			WHERE k.concept_id = $1 AND k.ord = x.mark`, id, marks, ords, queued); err != nil {
			return mapErr(err)
		}
	}
	// Last of the chunks: those no row took.
	if _, err := tx.ExecContext(ctx, `DELETE FROM chunks WHERE concept_id = $1 AND ord <= $2`, id, untakenOrd); err != nil {
		return mapErr(err)
	}
	if err := retitleFirst(ctx, tx, id, title, titled, norm); err != nil {
		return err // the store's own already: mapped again it would lose its code, and a race its round
	}
	return writeChunks(ctx, tx, id, key, title, fresh, norm)
}

// retitleFirst makes the normalised words of the chunks the title enters or leaves — a first chunk that stays and a
// chunk taken to or from the first ordinal — as a new chunk's are made (normColumns): only a row whose words or rule
// are not already these, and nothing when no chunk of the write is one. A row whose words are the same and whose rule is
// another's — the rule before made the first chunk's words of a heading and a text, as a title without a word does —
// takes the write's rule, and waits no longer. Under the normalisation off a row that had words loses them, as a chunk
// written with the setting off has none: the pass makes them again.
func retitleFirst(ctx context.Context, tx *sql.Tx, id int64, title string, rows []chunkRow, norm normRule) error {
	if len(rows) == 0 {
		return nil
	}
	ords, norms, rules := make([]int, len(rows)), make([]*string, len(rows)), make([]int16, len(rows))
	for i, k := range rows {
		norms[i], rules[i] = normColumns(norm, title, k.heading, k.text, k.ord)
		ords[i] = k.ord
	}
	_, err := tx.ExecContext(ctx, `UPDATE chunks k SET text_norm = x.norm, norm_rule = x.rule
		FROM unnest($2::int[], $3::text[], $4::int2[]) AS x(ord, norm, rule)
		WHERE k.concept_id = $1 AND k.ord = x.ord AND (k.text_norm IS DISTINCT FROM x.norm OR k.norm_rule IS DISTINCT FROM x.rule)`,
		id, ords, norms, rules)
	return mapErr(err)
}

// writeLinks replaces the concept's links: one edge per link whose target is stored — by its key, so a target of
// another bundle is never found — and none when the write names none.
func writeLinks(ctx context.Context, tx *sql.Tx, id int64, slug string, links []store.LinkInput) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM links WHERE src_id = $1`, id); err != nil {
		return mapErr(err)
	}
	seen := make(map[string]bool, len(links))
	var kinds, targets []string
	for _, l := range links {
		k := l.Kind + "\x00" + l.Path // a link twice is one edge
		if seen[k] {
			continue
		}
		seen[k] = true
		kinds, targets = append(kinds, l.Kind), append(targets, slug+"/"+l.Path)
	}
	if len(kinds) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO links (src_id, dst_id, kind)
		SELECT $1, t.id, x.kind FROM unnest($2::text[], $3::text[]) AS x(target, kind) JOIN concepts t ON t.key = x.target AND t.deleted_at IS NULL`, id, targets, kinds)
	return mapErr(err)
}

// writeTags replaces the concept's tags: a name is stored once, whatever concept first carried it, and the concept
// keeps the order of its own — a name twice is one tag.
func writeTags(ctx context.Context, tx *sql.Tx, id int64, tags []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM concept_tags WHERE concept_id = $1`, id); err != nil {
		return mapErr(err)
	}
	var names []string
	seen := make(map[string]bool, len(tags))
	for _, t := range tags {
		if !seen[t] {
			seen[t] = true
			names = append(names, t)
		}
	}
	if len(names) == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO tags (name) SELECT DISTINCT unnest($1::text[]) ON CONFLICT (name) DO NOTHING`, names); err != nil {
		return mapErr(err)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO concept_tags (concept_id, tag_id, position)
		SELECT $1, t.id, x.position::integer FROM unnest($2::text[]) WITH ORDINALITY AS x(name, position) JOIN tags t ON t.name = x.name`, id, names)
	return mapErr(err)
}
