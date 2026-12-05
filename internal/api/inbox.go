package api

import (
	"net/http"
	"strconv"

	"github.com/svetlovtech/capsa/internal/httpx"
)

// inbox answers a bundle's consolidation queue as the agent's inbox sees it
// (memory_inbox's own read): the waiting episodes after the cursor — an
// episode id, 0 the start — grouped by likeness, each group with its
// suggestion — a heuristic, never a decision — and its nearest concepts as
// candidates, best first. Without an embedding provider the page is in mode
// "time": the episodes in id order, one group each, no candidates. A bundle
// the token may not read answers not found, through the service. The console
// consolidates nothing here: a concept written from an episode is the
// agent's work.
func (h *Handler) inbox(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Inbox(r.Context(), adminToken(r), r.PathValue("slug"),
		queryInt64(r, "after", 0), httpx.QueryInt(r, "limit", 0))
	respond(w, out, err)
}

// inboxEpisode is one waiting episode in a window of its text: from offset,
// up to 4 KiB at a character's edge, with the offset of the rest when there
// is one. A consolidated episode is no longer the inbox's; one of a bundle
// the token may not read answers not found, like an unknown one. An id that
// is not a number is 0 to the service, which refuses it.
func (h *Handler) inboxEpisode(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		id = 0
	}
	out, err := h.svc.InboxEpisode(r.Context(), adminToken(r), r.PathValue("slug"), id,
		httpx.QueryInt(r, "offset", 0), httpx.QueryInt(r, "limit", 0))
	respond(w, out, err)
}

// queryInt64 reads an integer query parameter; empty or unparseable is the
// default. A negative one reaches the service, which refuses it.
func queryInt64(r *http.Request, key string, def int64) int64 {
	raw := r.URL.Query().Get(key)
	n, err := strconv.ParseInt(raw, 10, 64)
	if raw == "" || err != nil {
		return def
	}
	return n
}
