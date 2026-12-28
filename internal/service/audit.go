package service

import (
	"context"
	"encoding/json"

	"github.com/svetlovtech/capsa/internal/store"
)

// The audit policy of the service, decided with the change feed in mind (the
// feed reads the audit log): a write commits with its audit row or not at
// all. Every write that changes knowledge records its row in its own
// request; an import is a sequence of such requests, and its row says
// whether it completed — so the row is there whenever the write is, and a
// row that cannot be written takes the write back.
//
// auditNote is for the one row that is not the record of a change but a note
// about a run whose every change already has its own row: the summary of a
// lint fix (bundle.lint_fix). Such a row is best-effort: the run stands, and
// a failed row is logged. The row holds identifiers only, and so does the
// log line. It runs without the caller's cancellation and is bounded as the journal's row is
// (journalWriteTimeout): a statement that waits holds a fourth of a database's pool, and a context that runs
// out is the error the line says. The store is given: the base's own, when the run's rows stand in the
// database of the base.
func (s *Service) auditNote(ctx context.Context, repo store.AuditLog, tokenID, actor, action, bundleID, conceptPath string, detail any) {
	var raw json.RawMessage
	if detail != nil {
		raw, _ = json.Marshal(detail) //nolint:errchkjson // identifiers, counts and time values
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), journalWriteTimeout)
	defer cancel()
	err := repo.Audit(ctx, tokenID, actor, action, bundleID, conceptPath, raw)
	if err != nil {
		s.logger.Warn("capsa: audit row not written; the write stands", "action", action, "bundle", bundleID,
			"path", conceptPath, "error", auditFailure(err))
	}
}

// auditFailure says why an audit row failed without the row in it: the
// server's error is named by its code, because its message may quote what it
// refused.
func auditFailure(err error) string {
	// The store's errors carry the server's code alone and name their case;
	// shortErr keeps identifiers and drops the words, so no refused value of
	// a statement reaches the audit row.
	return shortErr(err)
}

// RecentAudit returns the newest audit rows.
func (s *Service) RecentAudit(ctx context.Context, limit int) ([]store.AuditEntry, error) {
	audit, err := s.repo.RecentAudit(ctx, min(max(limit, 1), 1000))
	return audit, wrap("recent audit", err)
}
