package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// taskReasonMax is the longest reason of a decline and the longest handoff of a release: the bound of a note's text.
const taskReasonMax = 2000

// ReceiptTask is the addressee's answer to an assign: okf.ReceiptSeen, or okf.ReceiptDeclined with its reason. The
// addressee alone answers — the account of the token equals the task's x-capsa-assign; another account's token and
// a token of the installation are refused with ErrForbidden, a task addressed to nobody with ErrInvalidTask, and
// nothing is written. A decline needs its reason (one to taskReasonMax characters after trimming, and one line — a
// line break in it is ErrInvalidTask, so no block value is ever written for a reason); a seen carries none. The
// receipt is two lines of the file's frontmatter, written as a new version through PutConcept under the
// lease's rule as every write of a Task is; the lifecycle status is not the receipt's to move. The audit row carries
// identifiers alone — the kind, never the reason.
func (s *Service) ReceiptTask(ctx context.Context, tok *store.Token, slug, conceptPath, kind, reason string) (*ConceptView, error) {
	reason = strings.TrimSpace(reason)
	switch {
	case kind == okf.ReceiptDeclined && (reason == "" || !utf8.ValidString(reason) || utf8.RuneCountInString(reason) > taskReasonMax):
		return nil, fmt.Errorf("%w: a declined receipt needs its reason, one to 2000 characters", ErrInvalidTask)
	case kind != okf.ReceiptSeen && kind != okf.ReceiptDeclined:
		return nil, fmt.Errorf("%w: the receipt is seen or declined", ErrInvalidTask)
	case kind == okf.ReceiptSeen && reason != "":
		return nil, fmt.Errorf("%w: a seen receipt carries no reason", ErrInvalidTask)
	case strings.ContainsAny(reason, lineBreaks):
		return nil, fmt.Errorf("%w: the reason of a receipt is one line, as the file keeps it", ErrInvalidTask)
	}
	b, repo, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	c, err := s.task(ctx, repo, b, conceptPath)
	if err != nil {
		return nil, err
	}
	if c.Assignee == "" {
		return nil, fmt.Errorf("%w: the task is addressed to nobody", ErrInvalidTask)
	}
	if tok.UserLogin == "" || tok.UserLogin != c.Assignee {
		return nil, fmt.Errorf("%w: the receipt is the addressee's alone", ErrForbidden)
	}
	// The keys are edited line by line, never re-marshalled, as the editor does; an empty value removes the line —
	// a seen carries no reason line.
	why := ""
	if reason != "" {
		why = yamlValue(reason)
	}
	content, err := setFrontmatterKeys(c.Content, map[string]string{okf.ReceiptKey: yamlValue(kind), okf.ReceiptReasonKey: why})
	if err != nil {
		return nil, err
	}
	v, _, err := s.PutConcept(ctx, tok, b.Slug, c.Path, content,
		append(orExpected(nil, c.Version), auditAs(store.ActionTaskReceipt, taskReceiptDetail(kind)), inBundle(b), justRead(c))...)
	if errors.Is(err, store.ErrLeaseHeld) {
		return nil, s.leaseTaken(ctx, repo, c, tok)
	}
	return v, err
}

// mayWriteReceipt applies the addressee's rule to the receipt of a whole-document write — the path the line edit
// refuses the receipt's keys on (refuseModelKey). The receipt is compared with the STORED task's, never with the
// incoming file alone, and as the two files carry it (receiptAsWritten): a write that changes the kind or the
// reason is refused unless the token's account is the stored task's addressee, as ReceiptTask judges it; a write
// that leaves both as they stand passes, so another writer edits the body of a task that carries a receipt. A
// file that names another addressee than the stored one beside any receipt is refused whatever the token: a
// reassign clears the receipt with the addressee it answered, and no whole-file write carries an answer onto a
// new addressee. A task addressed to nobody takes none. A new task is judged by the addressee its own file
// names — the only one there is. ownsFields is the write of a task tool that owns the fields: not asked, since
// an assign clears a receipt by its own rule. Nothing is written of a refusal.
func mayWriteReceipt(tok *store.Token, stored *store.Concept, c *okf.Concept, ownsFields bool) error {
	if ownsFields || c.Type != okf.TaskType && (stored == nil || stored.Type != okf.TaskType) {
		return nil
	}
	kind, reason := receiptAsWritten(c.Frontmatter)
	var knownKind, knownReason any
	addressee := ""
	if stored == nil {
		addressee = c.TaskAssign()
	} else {
		addressee = stored.Assignee
		// The receipt is read from the parsed file, never from the row's JSON: the guard compares the values as the
		// files carry them, and JSON gives a float64 for an integer, a string for a date and no key at all where the
		// block kept its raw text — a reason left as it stands would read as changed.
		if before, err := okf.ParseConcept(stored.Path, path.Dir(stored.Path), []byte(stored.Content)); err == nil {
			knownKind, knownReason = receiptAsWritten(before.Frontmatter)
		}
	}
	// A changed addressee beside a receipt — kept or changed — is the reassign the task tool clears by, judged
	// before the unchanged pass below would let the kept one by.
	if stored != nil && addressee != c.TaskAssign() && (kind != nil || reason != nil) {
		return fmt.Errorf("%w: a reassign clears the receipt with the addressee it answered", ErrInvalidTask)
	}
	if equalValues(kind, knownKind) && equalValues(reason, knownReason) {
		return nil
	}
	if addressee == "" {
		return fmt.Errorf("%w: the task is addressed to nobody", ErrInvalidTask)
	}
	if tok.UserLogin == "" || tok.UserLogin != addressee {
		return &policyError{reason: "the receipt is the addressee's alone", cause: ErrForbidden}
	}
	return nil
}

// receiptAsWritten returns the two keys of a receipt as the file carries them: the kind's value and the reason's,
// whatever the kind says — a reason beside a seen receipt, or beside none, is a value the guard sees, so no write
// puts one past the readers (TaskReceipt, receiptOf: the reason shows with a decline alone). Either is nil where
// the file has no such line or leaves it empty: both read as no value.
func receiptAsWritten(fm map[string]any) (kind, reason any) {
	return fm[okf.ReceiptKey], fm[okf.ReceiptReasonKey]
}

// taskReceiptDetail is what the audit row of a receipt carries: the kind — an identifier — and never the reason.
func taskReceiptDetail(kind string) map[string]any {
	return map[string]any{"receipt": kind}
}

// receiptOf reads a receipt from a stored row's frontmatter — the JSON the write keeps — through okf's reader of a
// parsed file, where the rule lives alone: the kind, and the reason with a decline alone.
func receiptOf(fm []byte) (kind, reason string) {
	if len(fm) == 0 {
		return "", ""
	}
	var m map[string]any
	if err := json.Unmarshal(fm, &m); err != nil {
		return "", ""
	}
	return (&okf.Concept{Type: okf.TaskType, Frontmatter: m}).TaskReceipt()
}
