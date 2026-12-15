package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
)

// The reviewed set, on both doors and of the admin scope alone: a base's regression cases, keeping one from a
// logged search, dropping one. A client never sends a question's text: the keep names the logged search by its id
// and gives the intended file; the question, the base, the tool and the mode are the service's to read.

// evalCasesView is GET /eval/cases' answer.
type evalCasesView struct {
	Cases []service.EvalCaseView `json:"cases"`
}

// evalCaseBody is what POST /eval/cases takes: the logged search's id, the intended file and, optionally, its
// section. Identifiers alone.
type evalCaseBody struct {
	Entry   int64  `json:"entry"`
	Path    string `json:"path"`
	Section string `json:"section,omitempty"`
}

// evalCaseBodyMax bounds the body of a keep: an id, a path and a heading are a few hundred bytes.
const evalCaseBodyMax = 8192

// evalCaseDroppedView is DELETE /eval/cases/{id}'s answer: the case that was dropped.
type evalCaseDroppedView struct {
	ID int64 `json:"id"`
}

// listEvalCases answers the cases of the base ?bundle= names — a base outside the token's reach 404, like an
// unknown one.
func (h *Handler) listEvalCases(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.EvalCases(r.Context(), adminToken(r), r.URL.Query().Get(keyBundle))
	respond(w, evalCasesView{Cases: out}, err)
}

// keepEvalCase keeps a case from a logged search: 201 when it is kept, 200 when the case stood already. The body
// is {"entry": 12, "path": "kettle/care", "section": "Descaling"}; another shape is 400, before the service is
// asked.
func (h *Handler) keepEvalCase(w http.ResponseWriter, r *http.Request) {
	var body evalCaseBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, evalCaseBodyMax))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.Entry < 1 || body.Path == "" {
		httpx.WriteError(w, http.StatusBadRequest, `the body is {"entry": <the logged search's id>, "path": <a path of the base>, "section": <a heading, optional>}`)
		return
	}
	view, created, err := h.svc.KeepEvalCase(r.Context(), adminToken(r), adminActor(r), body.Entry, body.Path, body.Section)
	if err != nil {
		respond(w, nil, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, view)
}

// dropEvalCase drops a case.
func (h *Handler) dropEvalCase(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "the id must be an integer")
		return
	}
	if err := h.svc.DropEvalCase(r.Context(), adminToken(r), adminActor(r), id); err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, evalCaseDroppedView{ID: id})
}
