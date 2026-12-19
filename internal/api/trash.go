package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// trashListView is the listing's answer: the rows of the trash, the setting's days (CAPSA_TRASH_DAYS, which the
// purge runs by — absent when the setting names no day) and, where a page stands after this one, the cursor that
// continues it.
type trashListView struct {
	Concepts   []service.TrashedView `json:"concepts"`
	Days       int                   `json:"days,omitempty"`
	NextCursor string                `json:"next_cursor,omitempty"`
}

// trashCursor is the cursor as the route makes it: the store's pair under a name of this route's own, bound to
// the base it was made for.
type trashCursor struct {
	Slug string `json:"slug"`
	store.TrashCursor
}

// listTrash lists a base's trash — the deleted concepts, the newest deletion first — on both doors behind the
// scope read: a listing; the restore stays the write it is. The base is a stored one, and the token's restriction
// holds on it as on every read: 404 for an unknown base and for one outside the token's list. A limit cuts the
// page and next_cursor continues it; a cursor of another base, or one this route did not make, is 400. With
// inspect=true the read is a look, not a use: no row in the journal.
func (h *Handler) listTrash(w http.ResponseWriter, r *http.Request) {
	inspect, ok := queryInspect(w, r)
	if !ok {
		return
	}
	if inspect {
		markUnjournaled(r)
	}
	slug := r.PathValue("slug")
	after, err := trashAfter(r.URL.Query().Get("cursor"), slug)
	if err != nil {
		respond(w, nil, err)
		return
	}
	page, err := h.svc.ListTrash(r.Context(), adminToken(r), slug, after, httpx.QueryInt(r, "limit", 0))
	if err != nil {
		respond(w, nil, err)
		return
	}
	view := trashListView{Concepts: page.Concepts, Days: page.Days}
	if page.Next.ID > 0 {
		raw, _ := json.Marshal(trashCursor{Slug: slug, TrashCursor: page.Next}) //nolint:errchkjson // a slug, a time and a number
		view.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	respond(w, view, nil)
}

// trashAfter is where a page of the trash starts: the start without a cursor; with one, the row it names when
// it is this base's own. Another base's cursor, or one this route did not make, is refused: following it would
// skip or repeat rows.
func trashAfter(cursor, slug string) (store.TrashCursor, error) {
	if cursor == "" {
		return store.TrashCursor{}, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	var c trashCursor
	if err != nil || json.Unmarshal(raw, &c) != nil {
		return store.TrashCursor{}, fmt.Errorf("%w: the cursor is not one this route made; start again without it", service.ErrInvalidSort)
	}
	if c.Slug != slug {
		return store.TrashCursor{}, fmt.Errorf("%w: the cursor belongs to another base; start again without it", service.ErrInvalidSort)
	}
	return c.TrashCursor, nil
}
