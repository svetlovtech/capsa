package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The reviewed set, on both doors and of the admin scope alone: a base's regression cases, keeping one from a
// logged search, dropping one; and a base's eval under the admin API alone — its figures and a page of its cases,
// identifiers alone. A client never sends a question's text: the keep names the logged search by its id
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

// evalListView is GET /bundles/{slug}/eval's answer: the bundle, the filter read back — absent where the page is
// every case —, the base's figures, the page's rows and next_cursor where the next page starts, absent on the
// last. Identifiers and figures alone: the question's text is in no field of it.
type evalListView struct {
	Bundle     string              `json:"bundle"`
	Result     string              `json:"result,omitempty"`
	Figures    store.EvalFigures   `json:"figures"`
	Cases      []store.EvalCaseRow `json:"cases"`
	NextCursor string              `json:"next_cursor,omitempty"`
}

// evalCursor is the route's opaque cursor: the page's filter and where the page stopped — the rank of its last row
// under the page's order and that row's id.
type evalCursor struct {
	Result string `json:"result,omitempty"`
	Rank   int64  `json:"rank"`
	ID     int64  `json:"id"`
}

// bundleEval answers one page of a base's eval — the quality of the search as the last run over the reviewed set
// left it: the base's figures and a page of its cases, identifiers alone, in their order. result filters the page —
// one of regressed, not_solved, target_missing, unrun, solved; absent, every case — and a result that is not one
// of the five, or a cursor this route did not make or of another page, is refused before anything is read. The
// token's restriction holds as on every read: a bundle it was not given answers as an unknown one.
func (h *Handler) bundleEval(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	slug, filter := r.PathValue("slug"), q.Get("result")
	ask := service.EvalQuery{Result: filter, Limit: httpx.QueryInt(r, "limit", 0)}
	if raw := q.Get("cursor"); raw != "" {
		b, err := base64.RawURLEncoding.DecodeString(raw)
		var c evalCursor
		if err != nil || json.Unmarshal(b, &c) != nil || c.Result != filter {
			respond(w, nil, fmt.Errorf("%w: the cursor belongs to another page; start again without it", service.ErrInvalidEvalResult))
			return
		}
		ask.After = store.EvalCasesCursor{Rank: c.Rank, ID: c.ID}
	}
	page, err := h.svc.EvalOf(r.Context(), adminToken(r), slug, &ask)
	if err != nil {
		respond(w, nil, err)
		return
	}
	view := evalListView{Bundle: slug, Result: filter, Figures: page.Figures, Cases: page.Cases}
	if page.Next.ID != 0 {
		raw, _ := json.Marshal(evalCursor{Result: filter, Rank: page.Next.Rank, ID: page.Next.ID})
		view.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	respond(w, view, nil)
}
