package api

import (
	"net/http"
	"strconv"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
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
//
// cursor is the other way to open the page: the position a page over
// several logs answered in next_cursor — no base named and a base of the
// token's outside the home —, where next is no number of one log and is
// not written. Over one log the cursor is read as the log's number, and
// the answer is as it always was.
//
// newest — alone, with no cursor — is the first page instead: the newest
// rows of the page's filter, newest first, with next the head of the whole
// log and has_more when older rows wait. The window is the filter's own: the
// newest changes of a bundle are shown whatever other bundles wrote after
// them. A cursor beside newest is a usage error: they are two reads.
func (h *Handler) changes(w http.ResponseWriter, r *http.Request) {
	since, ok := queryCursor(w, r, "since")
	if !ok {
		return
	}
	// cursor is the position a page over several logs answered in next_cursor: a text, read by the service —
	// one that does not decode, or beside since, is its refusal, 400 here.
	cursor := r.URL.Query().Get("cursor")
	newest := r.URL.Query().Has("newest")
	if newest && (since != nil || cursor != "") {
		httpx.WriteError(w, http.StatusBadRequest, "newest goes without a cursor")
		return
	}
	limit := httpx.QueryInt(r, "limit", 0)
	if newest {
		out, err := h.svc.RecentChangesCursor(r.Context(), adminToken(r), cursor, r.URL.Query().Get("bundle"), limit)
		respond(w, out, err)
		return
	}
	out, err := h.svc.ChangesCursor(r.Context(), adminToken(r), since, cursor, r.URL.Query().Get("bundle"), "", limit)
	respond(w, out, err)
}

// queries is the query log: the newest logged searches, newest first, below
// the id before when it is named — one page in one bound, with next, the id
// the next page starts below, and has_more. tool and mode filter the page
// when named. A row names its bundle, and no index is on it, so nothing
// filters by one; the log is the whole installation's: a restricted token
// is refused. The query text is on the screen; it never reaches a log line.
func (h *Handler) queries(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	before, ok := queryCursor(w, r, "before")
	if !ok {
		return
	}
	var below int64
	if before != nil {
		below = *before
	}
	out, err := h.svc.Queries(r.Context(), below, r.URL.Query().Get("tool"), r.URL.Query().Get("mode"),
		httpx.QueryInt(r, "limit", 0))
	respond(w, out, err)
}

// query is one logged search by its id — what a history row re-runs from:
// the query text is read by a number, so it travels in no URL. The whole
// installation's, as the log is.
func (h *Handler) query(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "the id must be an integer")
		return
	}
	out, err := h.svc.QueryByID(r.Context(), id)
	respond(w, out, err)
}

// audit is the audit log — the whole installation's, every row with the
// detail the store wrote: a restricted token is refused here. Over one
// log — every base in the home — since absent is the first page, the newest
// rows by limit, newest first, with next, the cursor a poll resumes after;
// since given is the page after that cursor, oldest first, with next and
// has_more. So a poll reads from where it stopped — never the newest rows
// of the whole log again.
//
// cursor opens the page as the feed's doors take it: over several logs —
// the home's log beside a database's — since absent is the baseline at
// every head, 0 the beginning of every log, and the page's own position
// leaves in next_cursor, where next is no number of one log and is not
// written. Over one log the cursor is read as the log's number, and the
// answer is as it always was. since beside cursor is refused, and so is
// since_time beside it, over one log as over several.
func (h *Handler) audit(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	since, ok := queryCursor(w, r, "since")
	if !ok {
		return
	}
	// cursor is the position a page over several logs answered in next_cursor: a text, read by the service —
	// one that does not decode, or beside since, is its refusal, 400 here.
	cursor := r.URL.Query().Get("cursor")
	if cursor != "" && r.URL.Query().Has("since_time") {
		respond(w, nil, service.ErrFeedTimeCursor)
		return
	}
	out, err := h.svc.AuditCursor(r.Context(), since, cursor, httpx.QueryInt(r, "limit", 100))
	respond(w, out, err)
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
