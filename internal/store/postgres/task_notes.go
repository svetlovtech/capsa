package postgres

// A task's journal: the notes a worker leaves behind the task. A note is a row of task_notes under the task's id,
// not a part of its body and never OKF content: an export writes none of it. The journal's order is the row's own
// id, an identity column, so parallel writers do not conflict. The text reaches the journal's reads and nothing
// else: no audit row, no log line.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// noteColumns reads the journal of a task: the note, when it was written, who wrote it and the text. At the head
// (the newest, newest first, at most $2), or below a note ($3 at most).
// A task in the trash has no journal to any reader: the notes stand, under the trash's one predicate.
const noteColumns = `SELECT n.id, n.at, COALESCE(n.data->>'actor', ''), n.data->>'text'
	FROM task_notes n JOIN concepts c ON c.id = n.concept_id AND c.deleted_at IS NULL WHERE n.concept_id = $1`

const (
	notesHead   = noteColumns + ` ORDER BY n.id DESC LIMIT $2`
	notesBefore = noteColumns + ` AND n.id < $2 ORDER BY n.id DESC LIMIT $3`
)

// noteCounts is how many notes each of the tasks carries; a task with no note has no row.
const noteCounts = `SELECT n.concept_id, count(*) FROM task_notes n
	JOIN concepts c ON c.id = n.concept_id AND c.deleted_at IS NULL WHERE n.concept_id = ANY($1::bigint[]) GROUP BY n.concept_id`

// noteHeads is noteCounts carrying each task's newest note: the greatest id behind the task is its newest, since
// the id is the journal's order.
const noteHeads = `SELECT h.concept_id, h.n, n.id, n.at, COALESCE(n.data->>'actor', ''), n.data->>'text'
	FROM (SELECT n.concept_id, count(*) AS n, max(n.id) AS id FROM task_notes n
		JOIN concepts c ON c.id = n.concept_id AND c.deleted_at IS NULL WHERE n.concept_id = ANY($1::bigint[]) GROUP BY n.concept_id) h
	JOIN task_notes n ON n.id = h.id`

// addNote appends a note to the journal of the task on the lane of taskLane, and reads the note back.
const addNote = `INSERT INTO task_notes (concept_id, at, data)
	SELECT concepts.id, now(), jsonb_build_object('actor', $4::text, 'text', $5::text)` + taskLane + ` RETURNING id, at`

// handoffNote is the note a concept write carries (store.WriteOptions.Handoff), written in the write's transaction
// under the lane that changed the task, after its version: the write's guards are the note's.
const handoffNote = `INSERT INTO task_notes (concept_id, at, data)
	VALUES ($1, now(), jsonb_build_object('actor', $2::text, 'text', $3::text)) RETURNING id, at`

// handoffOf is the handoff a concept write carries as it is stored — "" when it carries none — and its refusals,
// before anything is sent: a handoff is a note the write of a stored Task leaves, with its audit row and the token
// that notes. A creation, a concept of another type and a write without its row leave none.
func handoffOf(o *store.WriteOptions, c *store.Concept, b *store.Bundle) (string, error) {
	if o.Handoff == "" {
		return "", nil
	}
	if o.MustNotExist || c.Type != okf.TaskType || o.Audit == nil || o.Audit.TokenID == "" {
		return "", fmt.Errorf("%w: a handoff is a note the write of a stored Task leaves, with its audit row and the token that notes", store.ErrInvalidTaskNote)
	}
	return noteText(o.Handoff, b, c.Path)
}

// addHandoff writes the note the write carries into the task's journal, as the journal's own add does.
func addHandoff(ctx context.Context, q querier, conceptID int64, actor, text string) (*store.TaskNote, error) {
	var at sql.NullTime
	var note store.TaskNote
	if err := q.QueryRowContext(ctx, handoffNote, conceptID, actor, text).Scan(&note.ID, &at); err != nil {
		return nil, mapErr(err)
	}
	if at.Valid {
		note.At = utc(at.Time)
	}
	note.Actor, note.Text = actor, text
	return &note, nil
}

// noteText is a note's text as it is stored: trimmed, 1 to store.MaxTaskNoteText characters, with the bundle and
// the path its audit row names. Anything else is ErrInvalidTaskNote, before anything is sent.
func noteText(text string, b *store.Bundle, path string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > store.MaxTaskNoteText {
		return "", fmt.Errorf("%w: a note is 1 to %d characters, after trimming", store.ErrInvalidTaskNote, store.MaxTaskNoteText)
	}
	if b == nil || path == "" {
		return "", fmt.Errorf("%w: the audit row names the bundle and the task's path", store.ErrInvalidTaskNote)
	}
	return text, nil
}

// notesOf reads a page of one task's journal, newest first; nil when the page is empty.
func notesOf(ctx context.Context, q querier, statement string, args ...any) ([]store.TaskNote, error) {
	rows, err := q.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	var notes []store.TaskNote
	for rows.Next() {
		var (
			n  store.TaskNote
			at sql.NullTime
		)
		if err := rows.Scan(&n.ID, &at, &n.Actor, &n.Text); err != nil {
			return nil, mapErr(err)
		}
		if at.Valid {
			n.At = utc(at.Time)
		}
		notes = append(notes, n)
	}
	return notes, mapErr(rows.Err())
}

// journalHead is the newest notes of a task's journal, at most limit: what a claim reads back.
func journalHead(ctx context.Context, q querier, conceptID int64, limit int) ([]store.TaskNote, error) {
	return notesOf(ctx, q, notesHead, conceptID, limit)
}

// AddTaskNote appends a note to the journal of the task, in one transaction: the note, then its audit row
// task.note last, so a refused note writes no row. The lane is under the lease rule of a put: the holder notes
// freely; a lease of another token, ran out or not, refuses with ErrLeaseHeld and names the holder and the end. No
// Task of that bundle stands at that path: ErrNotFound. The row's detail carries the task's id and what the audit
// row adds, never the text. No version is written: a note is not a transition. A note by the holder of a live
// lease renews it between the note and its row, by renewNoted — a renewal's rule, the clock read as the statement
// runs, so an end a renewal left meanwhile is not moved backwards — and the row says renewed and the lease's end;
// a ran-out lease, and a writer that holds none, are left as they stand.
func (s *Store) AddTaskNote(ctx context.Context, conceptID int64, tokenID, text string, lease time.Duration, audit store.AuditRow, b *store.Bundle, path string) (store.TaskNote, store.TaskLease, bool, error) {
	const op = "add task note"
	text, err := noteText(text, b, path)
	if err != nil {
		return store.TaskNote{}, store.TaskLease{}, false, fmt.Errorf("%s: %w", op, err)
	}
	bundleID, err := s.bundleIDBySlug(ctx, b.Slug)
	if err != nil {
		return store.TaskNote{}, store.TaskLease{}, false, fmt.Errorf("%s: %w", op, err)
	}
	var (
		note    store.TaskNote
		l       leaseRow
		id      int64
		renewed bool
	)
	err = s.transact(ctx, func(tx *sql.Tx) error {
		// The write's side of a base's move: the registry's row is held to the end, and a base that was moved refuses the note.
		if err := holdBase(ctx, tx, bundleID); err != nil {
			return fmt.Errorf("%s: %w", op, err)
		}
		var at time.Time
		err := tx.QueryRowContext(ctx, addNote, conceptID, bundleID, path, tokenID, text).Scan(&note.ID, &at)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("%s: %w", op, laneRefused(ctx, tx, conceptID, bundleID, path, tokenID))
		case err != nil:
			return fmt.Errorf("%s: %w", op, mapErr(err))
		}
		note.At, note.Actor, note.Text = utc(at), tokenID, text
		if lease > 0 {
			err := tx.QueryRowContext(ctx, renewNoted, conceptID, tokenID, lease.Milliseconds()).Scan(l.scan(&id)...)
			switch {
			case errors.Is(err, sql.ErrNoRows):
			case err != nil:
				return fmt.Errorf("%s: renew the lease: %w", op, mapErr(err))
			default:
				renewed = true
			}
		}
		var more map[string]any
		if renewed {
			more = map[string]any{"renewed": true, "lease_until": l.lease(id, true).LeaseUntil.UTC().Format(time.RFC3339)}
		}
		return taskAuditRow(ctx, tx, conceptID, store.ActionTaskNote, audit, &store.Bundle{ID: bundleID, Slug: b.Slug}, path, more)
	})
	if err != nil {
		return note, store.TaskLease{}, false, err
	}
	s.wakeFeed()
	if !renewed {
		return note, store.TaskLease{}, false, nil
	}
	return note, l.lease(id, true), true, nil
}

// taskAuditRow writes the audit row of a task's write — a note's, a reorder's — in the write's transaction, under
// the bundle the write found. The action is the store's to name, whatever the caller passed. The detail carries the
// task's id, whether the write changed anything, more (the write's own identifiers) and what the caller's row adds.
func taskAuditRow(ctx context.Context, tx *sql.Tx, task int64, action string, audit store.AuditRow, b *store.Bundle, path string, more map[string]any) error {
	audit.Action = action
	detail := map[string]any{"task": task, detailChanged: true}
	maps.Copy(detail, more)
	maps.Copy(detail, audit.Extra)
	return auditRow(ctx, tx, audit, b, path, detail)
}

// ListTaskNotes reads a page of the task's journal, newest first: the notes whose id is below before (0 is the
// head), at most limit (store.TaskNotePage when limit is not positive). An unknown id is an empty page.
func (s *Store) ListTaskNotes(ctx context.Context, conceptID, before int64, limit int) ([]store.TaskNote, error) {
	if limit <= 0 {
		limit = store.TaskNotePage
	}
	var (
		notes []store.TaskNote
		err   error
	)
	if before > 0 {
		notes, err = notesOf(ctx, s.db, notesBefore, conceptID, before, limit)
	} else {
		notes, err = notesOf(ctx, s.db, notesHead, conceptID, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("list task notes: %w", err)
	}
	return notes, nil
}

// CountTaskNotes is how many notes each of the tasks carries, by the task's id. A task with no note is absent. No
// ids, no statement.
func (s *Store) CountTaskNotes(ctx context.Context, conceptIDs []int64) (map[int64]int, error) {
	if len(conceptIDs) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, noteCounts, conceptIDs)
	if err != nil {
		return nil, fmt.Errorf("count task notes: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	counts := map[int64]int{}
	for rows.Next() {
		var id, n int64
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("count task notes: %w", mapErr(err))
		}
		counts[id] = int(n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("count task notes: %w", mapErr(err))
	}
	return counts, nil
}

// TaskNoteHeads is CountTaskNotes carrying each task's newest note, in one statement. A task with no note is
// absent from both. No ids, no statement.
func (s *Store) TaskNoteHeads(ctx context.Context, conceptIDs []int64) (counts map[int64]int, heads map[int64]store.TaskNote, err error) {
	if len(conceptIDs) == 0 {
		return nil, nil, nil
	}
	rows, err := s.db.QueryContext(ctx, noteHeads, conceptIDs)
	if err != nil {
		return nil, nil, fmt.Errorf("task note heads: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	counts, heads = map[int64]int{}, map[int64]store.TaskNote{}
	for rows.Next() {
		var (
			task, n int64
			h       store.TaskNote
			at      sql.NullTime
		)
		if err := rows.Scan(&task, &n, &h.ID, &at, &h.Actor, &h.Text); err != nil {
			return nil, nil, fmt.Errorf("task note heads: %w", mapErr(err))
		}
		if at.Valid {
			h.At = utc(at.Time)
		}
		counts[task], heads[task] = int(n), h
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("task note heads: %w", mapErr(err))
	}
	return counts, heads, nil
}
