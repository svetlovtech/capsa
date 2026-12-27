package api

import (
	"net/http"
	"strconv"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// A connection's five routes — the admin API's alone (docs/files.md §4): the connections of a bundle, one
// made, changed, dropped, and «sync now». The bundle is asked before anything is read or written — the token's
// restriction as on every door, a foreign bundle as an unknown one — and the secret is taken by the body
// alone: no answer carries it, and the service reads it in the one method that calls the provider. The
// service's ConnectionInput has the JSON names: the body is read into it as it is. A view of a row is the store's
// Connection — the secret is not a field of it, and the cursor is in no JSON.

type connectionListView struct {
	Connections []store.Connection `json:"connections"`
	// Providers is the registry's names: the providers a connection is made of, for the console's choice.
	Providers []string `json:"providers"`
}

func (h *Handler) listConnections(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	out, err := h.svc.Connections(r.Context(), adminToken(r), slug)
	respond(w, connectionListView{Connections: out, Providers: h.svc.Providers()}, err)
}

func (h *Handler) createConnection(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var in service.ConnectionInput
	if err := httpx.ReadJSON(r, &in); err != nil {
		respond(w, nil, err)
		return
	}
	c, err := h.svc.CreateConnection(r.Context(), actorToken(r), slug, &in)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, c)
}

// patchConnection changes a connection in part: what the body leaves out stays as the connection's.
func (h *Handler) patchConnection(w http.ResponseWriter, r *http.Request) {
	slug, id, err := h.connectionRef(r)
	if err != nil {
		respond(w, nil, err)
		return
	}
	cur, err := h.svc.Connection(r.Context(), adminToken(r), slug, id)
	if err != nil {
		respond(w, nil, err)
		return
	}
	var in service.ConnectionInput
	if err := httpx.ReadJSON(r, &in); err != nil {
		respond(w, nil, err)
		return
	}
	in.FillFrom(cur)
	c, err := h.svc.UpdateConnection(r.Context(), actorToken(r), slug, id, &in)
	respond(w, c, err)
}

// connectionDeletedView is the answer of a connection deleted: the id of the row taken back.
type connectionDeletedView struct {
	Deleted int64 `json:"deleted"`
}

func (h *Handler) deleteConnection(w http.ResponseWriter, r *http.Request) {
	slug, id, err := h.connectionRef(r)
	if err != nil {
		respond(w, nil, err)
		return
	}
	respond(w, connectionDeletedView{Deleted: id}, h.svc.DeleteConnection(r.Context(), actorToken(r), slug, id))
}

func (h *Handler) syncConnection(w http.ResponseWriter, r *http.Request) {
	slug, id, err := h.connectionRef(r)
	if err != nil {
		respond(w, nil, err)
		return
	}
	counts, err := h.svc.SyncConnection(r.Context(), actorToken(r), slug, id)
	respond(w, counts, err)
}

// connectionRef reads a route's bundle and connection: the bundle first — a foreign one as an unknown one —
// then the id, which must be a number of a row.
func (h *Handler) connectionRef(r *http.Request) (slug string, id int64, err error) {
	slug = r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		return "", 0, err
	}
	id, err = strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		return "", 0, &httpx.StatusError{Code: http.StatusNotFound, Message: "the connection's id is a number of a row"}
	}
	return slug, id, nil
}
