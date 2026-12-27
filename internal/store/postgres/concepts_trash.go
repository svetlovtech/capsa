package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"

	"github.com/svetlovtech/capsa/internal/store"
)

// The trash's two ways back. A write of a path in the trash makes the concept live again as it writes (the upsert's
// lanes read the stored row in the trash or live); the restore is the request that brings one back and writes nothing
// of its content: the column is cleared and the version grows by one, in one statement — liveAgain —, and the
// concept's chunks take the store's normalised words (wordsAgain), in the same transaction.

// opRestore is the operation every error of the restore carries.
const opRestore = "restore concept"

// storedUnderKey reads the concept under the key as it stands, in the trash or live, with its two facts: whether
// it is in the trash, and whether a live lease sits on it. Only a write reads this way — every read is under the
// trash's predicate, and a concept in the trash answers as an unknown one. A concept that is not there is nil.
func storedUnderKey(ctx context.Context, q querier, key string) (c *store.Concept, trashed, held bool, err error) {
	row := q.QueryRowContext(ctx, `SELECT `+conceptColumns+`, c.deleted_at IS NOT NULL, c.lease_token IS NOT NULL AND c.lease_until > now()
		FROM concepts c WHERE c.key = $1`, key)
	c, err = scanConcept(func(dest ...any) error { return row.Scan(append(dest, &trashed, &held)...) })
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, false, nil
	}
	if err != nil {
		return nil, false, false, mapErr(err)
	}
	c.Trashed = trashed
	return c, trashed, held, nil
}

// liveAgain is the one statement that brings a concept back from the trash: the column is cleared and the version
// grows by one, under the version the read saw; a live lease on it refuses, whoever holds it. Its row, its chunks,
// its links and its near edges stand as they were. It writes no version row: the caller writes the one of the
// version the concept is brought back to (writeVersionRow), in the same transaction. Nothing written — the concept moved on since the read — answers
// errWriteAgain, a write's round to take again; a refused lease, ErrLeaseHeld.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func liveAgain(ctx context.Context, tx *sql.Tx, stored *store.Concept, o store.WriteOptions) error {
	rule, token, guarded := leaseRule(o, 3)
	query := `UPDATE concepts SET deleted_at = NULL, version = version + 1, updated_at = now()
		WHERE id = $1 AND version = $2 AND deleted_at IS NOT NULL`
	args, why := []any{stored.ID, stored.Version}, []any{stored.ID}
	if guarded {
		if token != nil {
			args, why = append(args, token), append(why, token)
		}
		//nolint:gosec // G202: the statement is the package's own text; a value travels as a parameter
		query += ` AND ` + rule
	}
	written, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return mapErr(err)
	}
	if n, err := written.RowsAffected(); err != nil || n == 0 {
		// The rule is written again at its place in the diagnostic: its parameter is the diagnostic's second.
		var version int
		var passes bool
		diagnostic, _, _ := leaseRule(o, 2)
		err := tx.QueryRowContext(ctx, `SELECT version, `+diagnostic+` FROM concepts WHERE id = $1`, why...).Scan(&version, &passes)
		switch {
		case errors.Is(err, sql.ErrNoRows), err == nil && version != stored.Version:
			return errWriteAgain
		case err != nil:
			return mapErr(err)
		case !passes:
			return store.ErrLeaseHeld
		}
		return errWriteAgain
	}
	return nil
}

// waitingWordsSQL reads what wordsAgain makes: the chunks of a concept that wait for their normalised words — none, or
// another rule's than the store's, as aChunkWaits counts them — with the words they are made of, as the pass reads
// them (chunksWithoutNormSQL): the concept's title, the heading and the text.
const waitingWordsSQL = `SELECT k.ord, COALESCE(k.data->>'heading', ''), k.text, COALESCE(c.data->>'title', '')
	FROM chunks k JOIN concepts c ON c.id = k.concept_id
	WHERE k.concept_id = $1 AND (k.text_norm IS NULL OR k.norm_rule <> $2)
	ORDER BY k.ord`

// setWordsSQL is one statement of a restore, of the shape of the pass's (setTextNormSQL): each chunk named takes the
// normalised words sent beside it and the rule they were made by.
const setWordsSQL = `UPDATE chunks k SET text_norm = v.norm, norm_rule = $3
	FROM unnest($2::int[], $4::text[]) AS v(ord, norm)
	WHERE k.concept_id = $1 AND k.ord = v.ord`

// wordsAgain makes the normalised words of a concept brought back from the trash the store's, in the transaction that
// brings it back. Its chunks carry the words of whatever rule stood when they were written — the pass never reads a
// concept in the trash — and left as they were, a chunk of another rule's words, or without any, would wait from the
// commit: the word search of the whole database would read a chunk's text until the pass reached the concept, and the
// nearest words would not score it. Each chunk that waits takes the words of its concept's title, its heading and its
// text, made by the rule a write of this store makes them by (normChunkText, the pass's normaliser) — a chunk of a
// newer rule's too: a concept brought back never carries the words of another rule, and no chunk of it waits after.
// Under the normalisation off — the zero rule — nothing is written, as no write does. The concept's row is the
// restore's from liveAgain's statement to the commit, and every write of its chunks takes that row first (the pass
// holds it FOR SHARE): the heading and the text read are the statement's own, and no guard stands on it. Nothing is
// counted and no row is written: the restore's audit row carries identifiers alone.
func wordsAgain(ctx context.Context, tx *sql.Tx, conceptID int64, rule normRule) error {
	if rule == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, waitingWordsSQL, conceptID, int16(rule))
	if err != nil {
		return mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	var page []normChunk
	for rows.Next() {
		var c normChunk
		if err := rows.Scan(&c.ord, &c.heading, &c.text, &c.title); err != nil {
			return mapErr(err)
		}
		page = append(page, c)
	}
	if err := rows.Err(); err != nil {
		return mapErr(err)
	}
	if len(page) == 0 {
		return nil
	}
	ords, norms := make([]int, len(page)), make([]string, len(page))
	for i, c := range page {
		ords[i], norms[i] = c.ord, normChunkText(c.title, c.heading, c.text, c.ord, rule)
	}
	if _, err := tx.ExecContext(ctx, setWordsSQL, conceptID, ords, int16(rule), norms); err != nil {
		return mapErr(err)
	}
	return nil
}

// RestoreConcept brings a concept back from the trash in one request: the column is cleared, the version grows by
// one, the concept's chunks take the store's normalised words (wordsAgain), and the audit row stands last in the same
// transaction — a refused row takes the restore back with it. The
// row's detail carries identifiers and flags alone. A path that is not in the trash answers ErrNotFound, as an
// unknown one; a path that is live again — a write took it after the delete — answers the write's conflict, with
// the version it stands at. A live lease on it refuses, whoever holds it. The concept is answered as it stands, read
// under the restore's own lock: nothing is asked of the database after the commit.
func (s *Store) RestoreConcept(ctx context.Context, bundleID, path string, audit store.AuditRow) (*store.Concept, error) {
	slug, err := s.bundleSlugByID(ctx, bundleID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", opRestore, err)
	}
	key := slug + "/" + path
	o := store.WriteOptions{AnyLeaseRefuses: true}
	var last error
	var out *store.Concept
	for range writeRounds {
		err = s.transact(ctx, func(tx *sql.Tx) error {
			// The write's side of a base's move: a base moved answers ErrMoved and nothing is restored in the old.
			if err := holdBase(ctx, tx, bundleID); err != nil {
				return fmt.Errorf("%s: %w", opRestore, err)
			}
			stored, trashed, held, err := storedUnderKey(ctx, tx, key)
			if err != nil {
				return fmt.Errorf("%s: %w", opRestore, err)
			}
			switch {
			case stored == nil:
				return store.ErrNotFound
			case !trashed:
				// Live again, whatever lease sits on it: the conflict names the path.
				return &store.VersionConflictError{Path: path, Stored: stored.Version, MustNotExist: true}
			case held:
				return store.ErrLeaseHeld
			}
			version := stored.Version + 1
			if err := liveAgain(ctx, tx, stored, o); err != nil {
				return fmt.Errorf("%s: %w", opRestore, err)
			}
			// Before the version's row, under the row liveAgain holds: the chunks' words are the store's from the commit,
			// and no search reads a text for the concept's sake.
			if err := wordsAgain(ctx, tx, stored.ID, s.writeRule()); err != nil {
				return fmt.Errorf("%s: %w", opRestore, err)
			}
			// The version the concept is brought back to has its row, as a changed write's does: the content as it
			// stands, under the restore's actor — an import's when the version it stands on was one, so the retention
			// keeps the version the concept stands at and an import still knows what it wrote.
			imported := false
			if err := tx.QueryRowContext(ctx, `SELECT imported FROM versions WHERE concept_id = $1 AND version = $2`, stored.ID, stored.Version).Scan(&imported); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%s: %w", opRestore, mapErr(err))
			}
			if err := writeVersionRow(ctx, tx, stored.ID, version, audit.Actor, imported, stored); err != nil {
				return fmt.Errorf("%s: %w", opRestore, err)
			}
			detail := maps.Clone(audit.Extra)
			if detail == nil {
				detail = map[string]any{}
			}
			detail["restored"], detail[detailChanged], detail["version"] = true, true, version
			if err := auditRow(ctx, tx, audit, &store.Bundle{ID: bundleID, Slug: slug}, path, detail); err != nil {
				return err
			}
			// The concept as the statements left it, read under the lock the restore holds until the commit.
			if err := tx.QueryRowContext(ctx, `SELECT updated_at FROM concepts WHERE id = $1`, stored.ID).Scan(&stored.UpdatedAt); err != nil {
				return fmt.Errorf("%s: %w", opRestore, mapErr(err))
			}
			stored.UpdatedAt, stored.Version, stored.Trashed = utc(stored.UpdatedAt), version, false
			out = stored
			return nil
		})
		if !errors.Is(err, errWriteAgain) && !race(err) {
			break
		}
		// The concept moved on between the read and the statement, or the server made the request the victim of
		// a cycle: read again, and sent again.
		last = err
	}
	if err != nil {
		if errors.Is(err, errWriteAgain) {
			// The rounds are over and it moved on every time: nothing was written.
			return nil, fmt.Errorf("%s: %w", opRestore, store.ErrConflict)
		}
		if race(err) {
			return nil, fmt.Errorf("%s: %w", opRestore, last)
		}
		return nil, err
	}
	s.wakeFeed()
	s.broughtBack()
	return out, nil
}

// opTrash is the operation every error of a delete carries.
const opTrash = "trash concept"

// putAway is the one statement that puts a concept in the trash: the column is set to the server's clock, under the
// version the read saw, and a live lease on it refuses, whoever holds it. Nothing written answers errWriteAgain, a
// write's round to take again — unless the concept is in the trash already, ErrNotFound, or a live lease holds it,
// ErrLeaseHeld.
func putAway(ctx context.Context, tx *sql.Tx, stored *store.Concept) error {
	written, err := tx.ExecContext(ctx, `UPDATE concepts SET deleted_at = now()
		WHERE id = $1 AND version = $2 AND deleted_at IS NULL AND (lease_token IS NULL OR lease_until <= now())`, stored.ID, stored.Version)
	if err != nil {
		return mapErr(err)
	}
	if n, err := written.RowsAffected(); err != nil || n == 0 {
		var version int
		var trashed, held bool
		err := tx.QueryRowContext(ctx, `SELECT version, deleted_at IS NOT NULL, lease_token IS NOT NULL AND lease_until > now()
			FROM concepts WHERE id = $1`, stored.ID).Scan(&version, &trashed, &held)
		switch {
		case errors.Is(err, sql.ErrNoRows), err == nil && trashed:
			return store.ErrNotFound
		case err != nil:
			return mapErr(err)
		case version != stored.Version:
			return errWriteAgain
		case held:
			return store.ErrLeaseHeld
		}
		return errWriteAgain
	}
	return nil
}

// TrashConcept puts a concept in the trash in one request — a door's delete: deleted_at is set to the server's clock
// and the audit row stands last in the same transaction, so a refused row takes nothing. The options carry the
// expected version: one that is not the stored version is the write's conflict; the lease rule is the trash's own,
// AnyLeaseRefuses — a concept a live lease sits on is not trashed, whoever holds it. A path that is not there, or is
// in the trash already, answers ErrNotFound, as an unknown one. An asset the options carry (WriteOptions.Asset)
// with a listing's number (UnderListing) holds the trash to it, as a gone-write is held. The concept's marks go
// with it; its row, its versions, its chunks and its links stay, and the concept is answered as it stood, in the
// trash.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (s *Store) TrashConcept(ctx context.Context, bundleID, path string, o store.WriteOptions, audit store.AuditRow) (*store.Concept, error) {
	slug, err := s.bundleSlugByID(ctx, bundleID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", opTrash, err)
	}
	key := slug + "/" + path
	o.AnyLeaseRefuses = true
	var last error
	var stored *store.Concept
	err = nil
	for range writeRounds {
		err = s.transact(ctx, func(tx *sql.Tx) error {
			// The write's side of a base's move: a base moved answers ErrMoved and nothing is trashed in the old.
			if err := holdBase(ctx, tx, bundleID); err != nil {
				return fmt.Errorf("%s: %w", opTrash, err)
			}
			read, trashed, held, err := storedUnderKey(ctx, tx, key)
			if err != nil {
				return fmt.Errorf("%s: %w", opTrash, err)
			}
			switch {
			case read == nil || trashed:
				return store.ErrNotFound
			case o.ExpectedVersion > 0 && o.ExpectedVersion != read.Version:
				// The version the caller had read is not the stored one: the write's conflict names the path.
				return &store.VersionConflictError{Path: path, Stored: read.Version, Expected: o.ExpectedVersion}
			case held:
				return store.ErrLeaseHeld
			}
			if o.Asset != nil {
				// The trash that finishes a deletion decided under a listing's number is held to it, as its gone-write
				// was: a page that named the file under the number since marks the row without a write, so the version
				// did not move — ErrAssetNamed, nothing trashed; a listing moved under it, ErrListingMoved.
				if err := holdListing(ctx, tx, o.Asset, read.ID); err != nil {
					return fmt.Errorf("%s: %w", opTrash, err)
				}
			}
			if err := putAway(ctx, tx, read); err != nil {
				return fmt.Errorf("%s: %w", opTrash, err)
			}
			// The trashed concept's marks go with it: a restored concept is reviewed anew.
			if err := clearReviewMarksOf(ctx, tx, bundleID, path); err != nil {
				return err
			}
			detail := maps.Clone(audit.Extra)
			if detail == nil {
				detail = map[string]any{}
			}
			detail["deleted"], detail[detailChanged], detail["version"] = true, true, read.Version
			if err := auditRow(ctx, tx, audit, &store.Bundle{ID: bundleID, Slug: slug}, path, detail); err != nil {
				return err
			}
			read.Trashed = true
			stored = read
			return nil
		})
		if !errors.Is(err, errWriteAgain) && !race(err) {
			break
		}
		// The concept moved on between the read and the statement, or the server made the request the victim of
		// a cycle: read again, and sent again.
		last = err
	}
	if err != nil {
		if errors.Is(err, errWriteAgain) {
			// The rounds are over and it moved on every time: nothing was written.
			return nil, fmt.Errorf("%s: %w", opTrash, store.ErrConflict)
		}
		if race(err) {
			return nil, fmt.Errorf("%s: %w", opTrash, last)
		}
		return nil, err
	}
	s.wakeFeed()
	return stored, nil
}
