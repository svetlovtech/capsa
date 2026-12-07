package api

import (
	"encoding/json"
	"net/http"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
)

// The search route as the playground reads it, and the /api/v1 shape of
// the same search: one run, two views.

// searchView is the search answer as the playground reads it: what
// memory_search answers — the mode, the hits, the flags — and beside it what
// explains the answer: how long it took and, on each hit, its place in the
// concept, the leg that placed it and the source's score under the
// reranker's. AgentAnswer is the same answer as memory_search shapes it —
// the object the tool builds, a JSON string, before the byte budget
// (CAPSA_MCP_MAX_RESULT_BYTES) shortens a longer one — and AgentBytes its
// length: the playground shows what the agent gets. The tool's own answer
// carries none of the explanation.
type searchView struct {
	service.Result
	Hits        []hitView `json:"hits"`
	LatencyMs   int       `json:"latency_ms"`
	AgentAnswer string    `json:"agent_answer"`
	AgentBytes  int       `json:"agent_bytes"`
}

// hitView is a hit with what explains it: its place in the concept, the leg
// that placed it, the source's score under the reranker's, and the model
// that made the chunk's vector — pending while it is not the configured
// identity's. Never the vector.
type hitView struct {
	service.Hit
	Ord            int      `json:"ord"`
	Source         string   `json:"source"`
	SearchScore    *float32 `json:"search_score,omitempty"`
	EmbeddingModel string   `json:"embedding_model,omitempty"`
	Pending        bool     `json:"pending"`
}

// search runs a search the way memory_search does, with the admin token as
// the caller: its bundle restriction holds in both search modes through the
// one filter they share, whether or not the request names a bundle. The
// service logs the search like any other, as a memory_search call.
func (h *Handler) search(w http.ResponseWriter, r *http.Request) {
	out, ok := h.searchRun(w, r)
	if !ok {
		return
	}
	// The agent's answer: the service's Result is what memory_search
	// marshals (its explanation is `json:"-"`), before the tool's byte
	// budget fits it. A client's library orders the keys its own way;
	// TestSearchAnswerBytes pins the document and the count of bytes against
	// /mcp on an answer that is under the budget.
	agent, err := json.Marshal(out)
	if err != nil {
		respond(w, nil, err)
		return
	}
	view := searchView{Result: *out, Hits: make([]hitView, len(out.Hits)), LatencyMs: out.LatencyMs,
		AgentAnswer: string(agent), AgentBytes: len(agent)}
	for i := range out.Hits {
		view.Hits[i] = hitView{Hit: out.Hits[i], Ord: out.Hits[i].Ord, Source: out.Hits[i].Source, SearchScore: out.Hits[i].SearchScore,
			EmbeddingModel: out.Hits[i].EmbeddingModel, Pending: out.Hits[i].Pending}
	}
	respond(w, view, nil)
}

// searchV1 is the search of /api/v1: the service's Result alone, the answer
// memory_search gives — none of the playground's explanation is v1's shape.
func (h *Handler) searchV1(w http.ResponseWriter, r *http.Request) {
	if out, ok := h.searchRun(w, r); ok {
		respond(w, out, nil)
	}
}

// searchRun reads the query's parameters and runs the search with the
// request's token; false when it has answered the error itself.
func (h *Handler) searchRun(w http.ResponseWriter, r *http.Request) (*service.Result, bool) {
	q := r.URL.Query()
	// rerank: "" and "on" leave the order to the server — a configured
	// reranker ranks; "off" leaves it out of this one search.
	var skip bool
	switch q.Get("rerank") {
	case "", "on":
	case "off":
		skip = true
	default:
		httpx.WriteError(w, http.StatusBadRequest, "rerank: on or off")
		return nil, false
	}
	// mode names the leg — vector or word; empty is the server's choice.
	out, err := h.svc.Search(r.Context(), adminToken(r), &service.Query{
		Text:       q.Get("q"),
		Bundle:     q.Get("bundle"),
		Limit:      httpx.QueryInt(r, "limit", 0),
		Mode:       q.Get("mode"),
		SkipRerank: skip,
	})
	if err != nil {
		respond(w, nil, err)
		return nil, false
	}
	return out, true
}
