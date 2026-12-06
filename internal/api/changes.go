package api

import (
	"net/http"
	"strconv"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/store"
)

// changes is the change feed on the admin API — the read memory_changes
// makes: what changed in the knowledge this token may see, oldest first,
// from a cursor, one page in one bound. since absent is a baseline at the
// head — no rows, and next the head, so that a poll starts there and
// replays nothing of the past; 0 is the beginning. bundle narrows the page
// to one bundle, which the token may read; without a name the token's
// restriction holds as on every read — so a restricted admin token is
// answered here, where the audit log answers it 403. A row is identifiers
// and a version, never a body; the route writes no log line.
func (h *Handler) changes(w http.ResponseWriter, r *http.Request) {
	since, ok := queryCursor(w, r, "since")
	if !ok {
		return
	}
	out, err := h.svc.Changes(r.Context(), adminToken(r), since, r.URL.Query().Get("bundle"),
		httpx.QueryInt(r, "limit", 0))
	respond(w, out, err)
}

// auditPage is the audit log's first page: the newest rows, and the cursor a
// poll resumes after — the newest row's, 0 before the first row.
type auditPage struct {
	Audit []store.AuditEntry `json:"audit"`
	Next  int64              `json:"next"`
}

// audit is the audit log — the whole installation's, every row with the
// detail the store wrote: a restricted token is refused here. since absent
// is the first page, the newest rows by limit, newest first, with next, the
// cursor a poll resumes after; since given is the page after that cursor,
// oldest first, with next and has_more. So a poll reads from where it
// stopped — never the newest rows of the whole log again.
func (h *Handler) audit(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	since, ok := queryCursor(w, r, "since")
	if !ok {
		return
	}
	limit := httpx.QueryInt(r, "limit", 100)
	if since != nil {
		out, err := h.svc.AuditSince(r.Context(), *since, limit)
		respond(w, out, err)
		return
	}
	rows, err := h.svc.RecentAudit(r.Context(), limit)
	if err != nil {
		respond(w, nil, err)
		return
	}
	page := &auditPage{Audit: rows}
	if len(rows) > 0 {
		page.Next = rows[0].ID
	}
	respond(w, page, nil)
}

// queryCursor reads a cursor parameter: absent is nil (the service's own
// default), a number is the cursor, and anything else is a usage error —
// never read as the beginning of a log.
func queryCursor(w http.ResponseWriter, r *http.Request, key string) (*int64, bool) {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return nil, true
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, key+" must be an integer")
		return nil, false
	}
	return &n, true
}
