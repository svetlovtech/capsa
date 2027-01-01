package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/searchshape"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The search route's parameters that memory_search takes too: a path, the
// stale filter, the bounds of the created and the updated range, the excluded
// paths, the source and the bounds of the generated range. One search, and
// what narrows the tool narrows the route.
const (
	paramPathPrefix    = "path_prefix"
	paramStale         = "stale"
	paramCreatedAfter  = "created_after"
	paramCreatedBefore = "created_before"
	paramUpdatedAfter  = "updated_after"
	paramUpdatedBefore = "updated_before"
	// The three that narrow the search alone: the excluded paths, given once a prefix; the source; and the
	// bounds of the generated range — the document's own date.
	paramExcludePathPrefixes = "exclude_path_prefixes"
	paramSource              = "source"
	paramGeneratedAfter      = "generated_after"
	paramGeneratedBefore     = "generated_before"
	// paramInspect marks a read as an inspection on the routes that take it: the GET of a concept and
	// the search — a look, not a use.
	paramInspect = "inspect"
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
	// ReadsUnavailable says the hits' counters could not be read after the search: no hit carries `reads` then, and
	// the console says «Counters unavailable» — «never opened» is said of a successful read that found no row.
	ReadsUnavailable bool `json:"reads_unavailable,omitempty"`
}

// hitView is a hit with what explains it: its place in the concept, the leg
// that placed it, the source's score under the reranker's, and the model
// that made the chunk's vector — pending while it is not the configured
// identity's. Never the vector.
//
// Reads is the document's counters of use as the console shows them (service.HitRead), read after the search
// (HitReads): absent where no row stands — never read, or gone since the search answered — and the console says
// «never opened». Nothing is written by it: the shows were the search's own. The admin route's alone.
type hitView struct {
	service.Hit
	Ord            int              `json:"ord"`
	Source         string           `json:"source"`
	SearchScore    *float32         `json:"search_score,omitempty"`
	EmbeddingModel string           `json:"embedding_model,omitempty"`
	Pending        bool             `json:"pending"`
	Reads          *service.HitRead `json:"reads,omitempty"`
}

// search runs a search the way memory_search does, with the admin token as
// the caller: its bundle restriction holds in both search modes through the
// one filter they share, whether or not the request names a bundle. The
// service logs the search like any other, as a memory_search call.
func (h *Handler) search(w http.ResponseWriter, r *http.Request) {
	out, ok := h.searchRun(w, r, service.DoorAdmin)
	if !ok {
		return
	}
	// The agent's answer: what memory_search shapes from the service's Result (its explanation is
	// `json:"-"`) — asked as the playground asks a search, with no fields and the bundle the query
	// names — before the tool's byte budget fits it: the same shaping the tool goes through. A
	// client's library orders the keys its own way.
	agent, err := json.Marshal(searchshape.Answer(out, nil, r.URL.Query().Get(keyBundle)))
	if err != nil {
		respond(w, nil, err)
		return
	}
	view := searchView{Result: *out, Hits: make([]hitView, len(out.Hits)), LatencyMs: out.LatencyMs,
		AgentAnswer: string(agent), AgentBytes: len(agent)}
	// The hits' counters are read after the search, beside its answer: the shows were the search's own, and this
	// read writes nothing. The agent's copy above was made before it and carries none.
	reads, err := h.svc.HitReads(r.Context(), adminToken(r), out)
	if err != nil {
		// The service has logged its one line of a count. The search is answered whole — a counter takes no hit
		// away — and says apart that the counters could not be read: no hit carries them, never «never opened».
		view.ReadsUnavailable = true
		reads = nil
	}
	for i := range out.Hits {
		hit := hitView{Hit: out.Hits[i], Ord: out.Hits[i].Ord, Source: out.Hits[i].Source, SearchScore: out.Hits[i].SearchScore,
			EmbeddingModel: out.Hits[i].EmbeddingModel, Pending: out.Hits[i].Pending}
		if reads != nil {
			hit.Reads = reads[i]
		}
		view.Hits[i] = hit
	}
	respond(w, view, nil)
}

// searchV1 is the search of /api/v1: the service's Result as it stands, each
// hit with its passage — none of the playground's explanation is v1's shape.
// It is not the answer memory_search gives: the tool shapes the same Result
// into a listing (searchshape.Answer), the document the console's search page shows
// as the agent's answer, and asks the service for the tool's default page — ten hits — where this
// route, with no limit, is answered the service's default.
func (h *Handler) searchV1(w http.ResponseWriter, r *http.Request) {
	if out, ok := h.searchRun(w, r, service.DoorAPI); ok {
		respond(w, out, nil)
	}
}

// searchRun reads the query's parameters and runs the search with the
// request's token; false when it has answered the error itself.
// door is the route the search came through, for its count: the admin API's or /api/v1's.
func (h *Handler) searchRun(w http.ResponseWriter, r *http.Request, door string) (*service.Result, bool) {
	q := r.URL.Query()
	// rerank is this one search's choice: "on" asks a configured reranker, "off" leaves it out, and
	// absent is the mode's default — the switch of the leg that answers (CAPSA_RERANK_WORDS,
	// CAPSA_RERANK_VECTOR).
	rerank := q.Get("rerank")
	if rerank != "" && rerank != "on" && rerank != "off" {
		httpx.WriteError(w, http.StatusBadRequest, "rerank: on or off")
		return nil, false
	}
	// A bound that is given and is neither a stamp with its offset nor a full date is refused before
	// anything is searched.
	after, before, updatedAfter, updatedBefore, err := createdRange(q)
	if err != nil {
		respond(w, nil, err)
		return nil, false
	}
	generatedAfter, generatedBefore, err := generatedRange(q)
	if err != nil {
		respond(w, nil, err)
		return nil, false
	}
	// An exclusion and a source are bounded as the service holds them (service.MaxFilterPrefixes,
	// service.MaxFilterRunes): past the bound they are refused before anything is searched.
	exclude, source, err := pathAndSource(q)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	// inspect marks a search that is a look, not a use: not logged, no show counted, no row of the journal.
	inspect, ok := queryInspect(w, r)
	if !ok {
		return nil, false
	}
	if inspect {
		markUnjournaled(r)
	}
	// mode names the leg — vector or word; empty is the server's choice.
	out, err := h.svc.Search(r.Context(), adminToken(r), &service.Query{
		Door:                door,
		Text:                q.Get("q"),
		Bundle:              q.Get(keyBundle),
		Limit:               httpx.QueryInt(r, paramLimit, 0),
		Mode:                q.Get("mode"),
		SkipRerank:          rerank == "off",
		RerankOn:            rerank == "on",
		PathPrefix:          q.Get(paramPathPrefix),
		Stale:               store.StaleFilter(q.Get(paramStale)),
		CreatedAfter:        after,
		CreatedBefore:       before,
		UpdatedAfter:        updatedAfter,
		UpdatedBefore:       updatedBefore,
		ExcludePathPrefixes: exclude, Source: source, GeneratedAfter: generatedAfter, GeneratedBefore: generatedBefore,
		Unlogged: inspect,
	})
	if err != nil {
		respond(w, nil, err)
		return nil, false
	}
	return out, true
}

// createdRange reads the bounds of the created and the updated range from the query: absent is the
// zero — that side is open — and a value given, empty or not, is read as memory_search reads it. The
// error names the parameter, never its value.
func createdRange(q url.Values) (after, before, updatedAfter, updatedBefore time.Time, err error) {
	for _, b := range []struct {
		name string
		at   *time.Time
	}{{paramCreatedAfter, &after}, {paramCreatedBefore, &before},
		{paramUpdatedAfter, &updatedAfter}, {paramUpdatedBefore, &updatedBefore}} {
		if !q.Has(b.name) {
			continue
		}
		if *b.at, err = service.ParseTimeBound(q.Get(b.name)); err != nil {
			return time.Time{}, time.Time{}, time.Time{}, time.Time{}, fmt.Errorf("%s: %w", b.name, service.ErrInvalidTime)
		}
	}
	return after, before, updatedAfter, updatedBefore, nil
}

// generatedRange reads the bounds of the generated range — the document's own date — as createdRange reads
// its four: absent is the zero, and a value given is read as memory_search reads it or refused, the
// parameter named and never its value.
func generatedRange(q url.Values) (after, before time.Time, err error) {
	for _, b := range []struct {
		name string
		at   *time.Time
	}{{paramGeneratedAfter, &after}, {paramGeneratedBefore, &before}} {
		if !q.Has(b.name) {
			continue
		}
		if *b.at, err = service.ParseTimeBound(q.Get(b.name)); err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("%s: %w", b.name, service.ErrInvalidTime)
		}
	}
	return after, before, nil
}

// pathAndSource reads the excluded paths and the source from the query and refuses what the tool refuses: an
// exclusion or a source that is empty or over the bound, and more exclusions than are taken. The bounds are the
// service's: a prefix and a source of 1 to service.MaxFilterRunes characters, at most service.MaxFilterPrefixes
// prefixes. The excluded paths are given once a prefix each; the source once. The error names the parameter and
// its bound, never a value.
func pathAndSource(q url.Values) (exclude []string, source string, err error) {
	exclude = q[paramExcludePathPrefixes]
	if len(exclude) > service.MaxFilterPrefixes {
		return nil, "", fmt.Errorf("%s: at most %d", paramExcludePathPrefixes, service.MaxFilterPrefixes)
	}
	for _, prefix := range exclude {
		if n := utf8.RuneCountInString(prefix); n == 0 || n > service.MaxFilterRunes {
			return nil, "", fmt.Errorf("%s: each is 1 to %d characters", paramExcludePathPrefixes, service.MaxFilterRunes)
		}
	}
	if q.Has(paramSource) {
		if n := utf8.RuneCountInString(q.Get(paramSource)); n == 0 || n > service.MaxFilterRunes {
			return nil, "", fmt.Errorf("%s: 1 to %d characters", paramSource, service.MaxFilterRunes)
		}
		source = q.Get(paramSource)
	}
	return exclude, source, nil
}
