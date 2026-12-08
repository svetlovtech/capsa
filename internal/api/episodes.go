package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/store"
)

// The episode routes of the admin API: the bundle's log, and the mark that
// clears the consolidation queue.

// listEpisodes is the bundle's episode log as the console lists it: the
// newest episodes with their state — waiting, or consolidated with an
// outcome — and the concepts that cite each, plus how many still wait. A
// bundle the token may not read answers not found, through the service.
func (h *Handler) listEpisodes(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Episodes(r.Context(), adminToken(r), r.PathValue("slug"), episodeFilter(r), httpx.QueryInt(r, "limit", 50))
	respond(w, out, err)
}

// consolidateEpisodes marks episodes consolidated, as memory_consolidate
// does: a person clears junk from the queue with it. The bundle must exist
// (404) and one outside a restricted token's list is refused (403); the
// mark runs under "admin:<token name>", like every write here.
func (h *Handler) consolidateEpisodes(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req consolidateBody
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	out, err := h.svc.Consolidate(r.Context(), actorToken(r), slug, req.Episodes, req.Outcome, req.Paths, req.Task)
	respond(w, out, err)
}

// episodeFilter is the log's filter from the query: a window — `since` and
// `until`, each on its own — an actor, a text and the waiting alone, every
// one optional. A bound that is no time is no bound.
func episodeFilter(r *http.Request) store.EpisodeFilter {
	f := store.EpisodeFilter{Actor: r.URL.Query().Get("actor"), Text: r.URL.Query().Get("q")}
	if raw := r.URL.Query().Get("since"); raw != "" {
		if at, err := time.Parse(time.RFC3339, raw); err == nil {
			f.Since = at
		}
	}
	if raw := r.URL.Query().Get("until"); raw != "" {
		if at, err := time.Parse(time.RFC3339, raw); err == nil {
			f.Until = at
		}
	}
	if raw := r.URL.Query().Get("waiting"); raw != "" {
		f.Waiting, _ = strconv.ParseBool(raw)
	}
	return f
}
