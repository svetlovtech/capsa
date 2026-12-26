package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The journal on the API: one recorder around every route of /api/v1 and /api/admin, inside the bearer gate —
// the token is known there, and a call the gate refuses (no credentials, a scope the token lacks) is no row.
// After the answer a row carries the method and the route's pattern, never the raw path: a path holds a slug
// or a concept's path, and the slug alone is kept — the route's own {slug}, and where the route has none, the
// bundle its query names (the search, the change feed). On the one route that reads a concept, the GET of its
// file, the row keeps the key of the concept the read found too (target) — the store's own, never the
// request's path; no other route's does. The actor is the token's name as the audit log carries it on this
// door. A call its handler marks as unjournaled — an inspected read, with inspect=true — is the one
// exception: no row is written for it. An export of a base is never excepted: its call is a row whatever
// the switch says (route.alwaysJournaled).

// journalMark is the mark of a request whose call is no row of the journal.
type journalMark struct{}

// notJournaled wraps a route whose own call the journal does not keep: the journal's read.
func notJournaled(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h(w, r.WithContext(context.WithValue(r.Context(), journalMark{}, true)))
	}
}

// journaled is the recorder of one route: around the handler, inside the gate. The token's last use is noted
// on every call the gate admitted; the row is written after the answer, with the status the handler wrote —
// 200 when it wrote none — and on every end of the handler: an export whose client went away ends in a
// panic, and its call is a row all the same. The row names the route's own {slug}, or the bundle of the
// query on a route that reads one (bundleQuery) — and only a slug by the one grammar: the path and the query
// are the client's, and a value that is not a slug is never kept. A line kept whatever a session's switch
// says (alwaysJournaled) is recorded without the switch's exemption.
func journaled(svc *service.Service, name string, bundleQuery, alwaysJournaled bool, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := adminToken(r)
		if tok == nil {
			h(w, r)
			return
		}
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		target, unjournaled := new(string), new(bool)
		ctx := context.WithValue(context.WithValue(r.Context(), targetKey{}, target), unjournaledKey{}, unjournaled)
		r = r.WithContext(ctx)
		// A session's GET that carries inspect=true is a look, not a use, whatever route answers it: the console's
		// switch marks every read of a page with it, and a row is left out here for the routes that count nothing to
		// begin with — the bundles' listing, the change feed, the misses, a board, a hygiene — as the concept's GET
		// and the search leave theirs out on both doors. Never on a line that is kept whatever the switch says: an
		// export is a read out of the installation, and its record stays. A bearer's call is a row as before: the
		// switch is the console's. Another value of the parameter is the handler's business.
		if !alwaysJournaled && bearer.SessionOf(ctx) != nil && r.Method == http.MethodGet && r.URL.Query().Get(paramInspect) == "true" {
			*unjournaled = true
		}
		// Deferred, so that it runs when the handler panics too. Nothing is recovered on the way: the panic
		// goes on to the server, which ends the answer of an export as the handler meant it to.
		defer journalCall(ctx, svc, tok, name, bundleQuery, target, unjournaled, r, sw, start)
		h(sw, r)
	}
}

// unjournaledKey is where the recorder keeps the mark a handler leaves on a call the journal is not told
// of: raised through markUnjournaled, read by the recorder after the call.
type unjournaledKey struct{}

// markUnjournaled tells the recorder that the call leaves no row: an inspected read — the GET of a concept
// or the search with inspect=true, a look and not a use. The token's use is noted as on every call, and a
// call the gate refused is no row, as before.
func markUnjournaled(r *http.Request) {
	if mark, is := r.Context().Value(unjournaledKey{}).(*bool); is {
		*mark = true
	}
}

// targetKey is where the recorder keeps the key of the concept a call's read found: the handler of the one
// route that reads a concept sets it through readFound — from the view the service answered, under the one
// rule of a key (service.JournalTarget) — and the recorder reads it after the call. No path of a request is
// read for it, and a call that read no concept keeps none.
type targetKey struct{}

// readFound notes the concept a read found: its key, for the call's row. A read that answered no concept
// leaves the key as it was — empty.
func readFound(r *http.Request, v *service.ConceptView) {
	if key, is := r.Context().Value(targetKey{}).(*string); is {
		*key = service.JournalTarget(v)
	}
}

// journalCall ends one recorded call: the token's use is noted, and the row — the slug the call names, kept
// only when it is a slug by the one grammar, the key of the concept its read found, the status that went out
// and the wall time — is written unless the call is the journal's own read or its handler marked it.
func journalCall(ctx context.Context, svc *service.Service, tok *store.Token, name string, bundleQuery bool, target *string, unjournaled *bool, r *http.Request, sw *statusWriter, start time.Time) {
	svc.TokenUsed(ctx, tok)
	if *unjournaled || r.Context().Value(journalMark{}) == true {
		return
	}
	slug := r.PathValue("slug")
	if slug == "" && bundleQuery {
		slug = r.URL.Query().Get("bundle")
	}
	if !service.ValidSlug(slug) {
		slug = ""
	}
	svc.Journal(ctx, &store.JournalEntry{
		At: start, TokenID: tok.ID, Actor: adminActor(r), Kind: store.JournalAPI, Name: name, Bundle: slug, Target: *target,
		Status: strconv.Itoa(sw.status), Ms: int(time.Since(start).Milliseconds()),
	})
}

// statusWriter remembers the status the handler wrote.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// routeName is what a row names a route: the method and the route's pattern as the table of routes names it
// under its prefix — never the raw path.
func routeName(prefix string, rt *route) string {
	return rt.method + " " + prefix + rt.pattern
}

// journalView is one page of the journal as the route answers it.
type journalView struct {
	Journal []store.JournalEntry `json:"journal"`
	Next    int64                `json:"next"`
	HasMore bool                 `json:"has_more"`
}

// journal is the journal — the calls of the tools and of the routes, identifiers alone. A session answers the
// rows it may read: its own calls, and every row of a base it owns (service.JournalPageOf). A bearer answers as
// before, for the whole installation, by the admin scope: a restricted token is refused, as on the audit log.
// since absent is a baseline at the head:
// no rows, and next the head; 0 is the beginning, and the rows that follow come oldest first. kind, token
// (a token's id) and bundle narrow the page. The call that reads the journal writes no row of its own.
func (h *Handler) journal(w http.ResponseWriter, r *http.Request) {
	since, ok := queryCursor(w, r, "since")
	if !ok {
		return
	}
	q := r.URL.Query()
	if sess := bearer.SessionOf(r.Context()); sess != nil {
		out, err := h.svc.JournalPageOf(r.Context(), sess, since, q.Get("kind"), q.Get("token"), q.Get("bundle"), httpx.QueryInt(r, "limit", 0))
		if err != nil {
			respond(w, nil, err)
			return
		}
		respond(w, &journalView{Journal: out.Journal, Next: out.Next, HasMore: out.HasMore}, nil)
		return
	}
	if !wholeInstallation(w, r) {
		return
	}
	out, err := h.svc.JournalPage(r.Context(), since, q.Get("kind"), q.Get("token"), q.Get("bundle"), httpx.QueryInt(r, "limit", 0))
	if err != nil {
		respond(w, nil, err)
		return
	}
	respond(w, &journalView{Journal: out.Journal, Next: out.Next, HasMore: out.HasMore}, nil)
}
