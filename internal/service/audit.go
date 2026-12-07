package service

import (
	"context"
	"encoding/json"

	"github.com/svetlovtech/capsa/internal/store"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The audit policy of the service, decided with the change feed in mind (the
// feed reads the audit log): a write commits with its audit row or not at
// all. Every write that changes knowledge records its row in its own
// request — a concept write (store.WriteOptions.Audit), an episode, a
// token, a bundle, a task transition (the status write's row is the
// transition's); an import is a sequence of such requests, and its row says
// whether it completed — so the row is there whenever the write is, and a
// row that cannot be written takes the write back: the caller is told, and
// nothing half-landed.
//
// audit is for the one row that is not the record of a change but a note
// about a run whose every change already has its own row: the summary of a
// lint fix (bundle.lint_fix; each fixed concept is a concept.put in its own
// write). Such a row is best-effort: the run stands, and a failed row is
// logged — a warning with the identifiers of the write (action, bundle,
// path) and the database's error code, which is what tells an operator what
// the log is missing. The row holds identifiers only, and so does the log
// line. It runs without the caller's cancellation.
func (s *Service) audit(ctx context.Context, tokenID, actor, action, bundleID, conceptPath string, detail any) {
	var raw json.RawMessage
	if detail != nil {
		raw, _ = json.Marshal(detail) //nolint:errchkjson // identifiers, counts and time values
	}
	err := s.repo.Audit(context.WithoutCancel(ctx), tokenID, actor, action, bundleID, conceptPath, raw)
	if err != nil {
		s.logger.Warn("capsa: audit row not written; the write stands", "action", action, "bundle", bundleID,
			"path", conceptPath, "error", auditFailure(err))
	}
}

// auditFailure says why an audit row failed without the row in it: the
// server's error is named by its code, because its message may quote what it
// refused.
func auditFailure(err error) string {
	if code := helixdb.CodeOf(err); code != "" {
		return "code=" + code
	}
	return shortErr(err)
}

// RecentAudit returns the newest audit rows.
func (s *Service) RecentAudit(ctx context.Context, limit int) ([]store.AuditEntry, error) {
	audit, err := s.repo.RecentAudit(ctx, min(max(limit, 1), 1000))
	return audit, wrap("recent audit", err)
}
