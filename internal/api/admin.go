// Package api holds the admin HTTP handlers under /api/admin: the bundles,
// concepts (read, written and searched), tokens, statistics, the query log
// and the audit log. Every route needs a bearer token with the admin scope. A
// token restricted to some bundles sees only those bundles, their concepts
// and episodes; the routes that show the whole installation (status,
// statistics, queries, audit, tokens, creating bundles) need an unrestricted
// admin token.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Prefix is where the admin API is mounted.
const Prefix = "/api/admin"

// Handler holds the admin handlers.
type Handler struct {
	svc *service.Service
}

// NewHandler creates the handler.
func NewHandler(svc *service.Service) *Handler { return &Handler{svc: svc} }

// Register mounts the admin routes on the mux, each behind the admin scope.
func (h *Handler) Register(mux *http.ServeMux) {
	route := func(method, pattern string, next http.HandlerFunc) {
		mux.Handle(method+" "+Prefix+pattern, bearer.WrapAdmin(h.svc, store.ScopeAdmin, next))
	}
	route("GET", "/bundles", h.listBundles)
	route("POST", "/bundles", h.createBundle)
	route("DELETE", "/bundles/{slug}", h.deleteBundle)
	route("GET", "/bundles/{slug}/concepts", h.listConcepts)
	route("GET", "/bundles/{slug}/concepts/{path...}", h.getConcept)
	route("PUT", "/bundles/{slug}/concepts/{path...}", h.putConcept)
	// A concept's versions and chunks are named by the path after the kind:
	// the mux cannot follow a {path...} wildcard with a literal, so
	// …/concepts/{path...}/versions is no pattern it takes. One version is
	// the singular, its number before the path: …/versions/{n}/{path...}
	// would take every two-segment path of the list.
	route("GET", "/bundles/{slug}/versions/{path...}", h.listVersions)
	route("GET", "/bundles/{slug}/version/{n}/{path...}", h.getVersion)
	route("GET", "/bundles/{slug}/chunks/{path...}", h.listChunks)
	route("GET", "/bundles/{slug}/lease/{path...}", h.getLease)
	// The map of the bundle: its concepts as stars and its links as lines.
	route("GET", "/bundles/{slug}/graph", h.bundleGraph)
	// The pulse's counts: a token's bundles, never the whole installation.
	route("GET", "/pulse", h.pulse)
	route("GET", "/bundles/{slug}/episodes", h.listEpisodes)
	// The queue as the agent's inbox (the literal wins over the id below
	// it), then one waiting episode by its id.
	route("GET", "/bundles/{slug}/episodes/inbox", h.inbox)
	// The queue counted: what waits by age, and what came out by outcome.
	route("GET", "/bundles/{slug}/episodes/funnel", h.funnel)
	route("GET", "/bundles/{slug}/episodes/{id}", h.inboxEpisode)
	route("POST", "/bundles/{slug}/episodes/consolidate", h.consolidateEpisodes)
	route("GET", "/search", h.search)
	route("GET", "/status", h.status)
	route("GET", "/bundles/{slug}/lint", h.lintBundle)
	route("POST", "/bundles/{slug}/lint/fix", h.lintFix)
	route("GET", "/bundles/{slug}/tasks", h.listTasks)
	route("GET", "/bundles/{slug}/tasks/board", h.taskBoard)
	route("POST", "/bundles/{slug}/tasks/move", h.taskMove)
	route("GET", "/bundles/{slug}/tasks/edit", h.taskForm)
	route("POST", "/bundles/{slug}/tasks/edit", h.taskEdit)
	route("POST", "/bundles/{slug}/tasks", h.createTask)
	// A transition names its action in the path and the task in the body: the
	// mux cannot follow a {...} wildcard with a literal, so a task's path
	// cannot be followed by /claim.
	route("POST", "/bundles/{slug}/tasks/claim", h.claimTask)
	route("POST", "/bundles/{slug}/tasks/claim-next", h.claimNextTask)
	route("POST", "/bundles/{slug}/tasks/renew", h.renewTask)
	route("POST", "/bundles/{slug}/tasks/complete", h.completeTask)
	route("POST", "/bundles/{slug}/tasks/fail", h.failTask)
	route("POST", "/bundles/{slug}/tasks/release", h.releaseTask)
	route("POST", "/bundles/{slug}/tasks/cancel", h.cancelTask)
	route("POST", "/bundles/{slug}/tasks/reopen", h.reopenTask)
	route("POST", "/bundles/{slug}/tasks/reorder", h.reorderTask)
	// The journal of a task: the task's path is in the query and in the
	// body, as the transitions' — a task's path cannot be followed by a
	// literal.
	route("GET", "/bundles/{slug}/tasks/notes", h.listTaskNotes)
	route("POST", "/bundles/{slug}/tasks/notes", h.addTaskNote)
	route("GET", "/bundles/{slug}/skills", h.listSkills)
	route("GET", "/bundles/{slug}/skills/{name...}", h.getSkill)
	route("PUT", "/bundles/{slug}/skills/{name...}", h.putSkill)
	route("POST", "/bundles/{slug}/skills/deprecate", h.deprecateSkill)
	route("GET", "/tokens", h.listTokens)
	route("POST", "/tokens", h.createToken)
	route("DELETE", "/tokens/{id}", h.revokeToken)
	route("GET", "/stats", h.stats)
	route("GET", "/queries", h.queries)
	route("GET", "/queries/{id}", h.query)
	route("GET", "/changes", h.changes)
	route("GET", "/audit", h.audit)
	h.registerLogin(mux) // the login's three routes, outside the bearer
}

func (h *Handler) listBundles(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListBundles(r.Context())
	if err != nil {
		respond(w, nil, err)
		return
	}
	if tok := adminToken(r); tok != nil && len(tok.BundleIDs) > 0 {
		visible := out[:0]
		for i := range out {
			if tok.AllowsBundle(out[i].ID) {
				visible = append(visible, out[i])
			}
		}
		out = visible
	}
	respond(w, out, nil)
}

func (h *Handler) createBundle(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	var req struct {
		Slug        string `json:"slug"`
		Title       string `json:"title"`
		Description string `json:"description"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	out, err := h.svc.CreateBundle(r.Context(), adminActor(r), req.Slug, req.Title, req.Description)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"id": out.ID, "slug": out.Slug, "title": out.Title, "description": out.Description})
}

func (h *Handler) deleteBundle(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.allowed(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	respond(w, map[string]string{"deleted": slug}, h.svc.DeleteBundle(r.Context(), adminActor(r), slug))
}

func (h *Handler) listConcepts(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListConcepts(r.Context(), adminToken(r), r.PathValue("slug"), r.URL.Query().Get("prefix"),
		r.URL.Query().Get("include_deprecated") == "true")
	respond(w, map[string]any{"concepts": out}, err)
}

func (h *Handler) getConcept(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.GetConcept(r.Context(), adminToken(r), r.PathValue("slug"), r.PathValue("path"))
	respond(w, out, err)
}

// putConcept stores a concept's whole file, the way the console's editor
// does. The bundle must exist: memory_put would create it on first use, but
// here bundles are made through POST /bundles, which audits. expected_version,
// when sent, is the version the editor opened: a concept that changed since
// (or, with 0, one that exists already) answers 409 and is left alone. The
// check is a read before the write, not an atomic compare-and-set: it catches
// a stale editor, not a write that lands between the two.
func (h *Handler) putConcept(w http.ResponseWriter, r *http.Request) {
	slug, conceptPath := r.PathValue("slug"), r.PathValue("path")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req struct {
		Content         string `json:"content"`
		ExpectedVersion *int   `json:"expected_version"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	tok := adminToken(r)
	if req.ExpectedVersion != nil {
		current, err := h.svc.GetConcept(r.Context(), tok, slug, conceptPath)
		switch {
		case errors.Is(err, service.ErrNoBundle), errors.Is(err, store.ErrNotFound):
			if *req.ExpectedVersion != 0 {
				httpx.WriteError(w, http.StatusConflict, fmt.Sprintf("concept %s does not exist; the editor expected version %d", conceptPath, *req.ExpectedVersion))
				return
			}
		case err != nil:
			respond(w, nil, err)
			return
		case current.Version != *req.ExpectedVersion:
			httpx.WriteError(w, http.StatusConflict, fmt.Sprintf("concept %s is at version %d; the editor opened version %d", conceptPath, current.Version, *req.ExpectedVersion))
			return
		}
	}
	// The service audits and signs under the token's name; through the admin
	// API that is "admin:<name>", like every other write here.
	v, created, err := h.svc.PutConcept(r.Context(), actorToken(r), slug, conceptPath, req.Content)
	if err != nil {
		respond(w, nil, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, map[string]any{
		"bundle": v.Bundle, "path": v.Path, "version": v.Version, "created": created,
		"status": v.Status, "trust_tier": v.TrustTier,
	})
}

// listVersions lists a concept's versions, newest first: the number, the
// actor, the time and the size of each, never the content — one version is
// getVersion. before is the lowest version the last page showed; limit 0 is
// the default page. A bundle outside the token's restriction, or a concept
// that is not there, answers 404, through the service.
func (h *Handler) listVersions(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ConceptVersions(r.Context(), adminToken(r), r.PathValue("slug"), r.PathValue("path"),
		max(httpx.QueryInt(r, "before", 0), 0), httpx.QueryInt(r, "limit", 0))
	respond(w, out, err)
}

// getVersion answers one version of a concept as it was written. A number
// that is no version answers 404, like a concept that is not there.
func (h *Handler) getVersion(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 1 {
		respond(w, nil, fmt.Errorf("%w: version %q", store.ErrNotFound, r.PathValue("n")))
		return
	}
	out, err := h.svc.ConceptVersion(r.Context(), adminToken(r), r.PathValue("slug"), r.PathValue("path"), n)
	respond(w, out, err)
}

// listChunks lists a concept's chunks in ordinal order: the place, the
// heading, the size of the text, a hash of it and the state of its vector.
// after is the last ordinal the previous page showed (absent: from the
// first); limit 0 is the default page.
func (h *Handler) listChunks(w http.ResponseWriter, r *http.Request) {
	after := -1
	if r.URL.Query().Has("after") {
		after = httpx.QueryInt(r, "after", -1)
	}
	out, err := h.svc.ConceptChunks(r.Context(), adminToken(r), r.PathValue("slug"), r.PathValue("path"),
		after, httpx.QueryInt(r, "limit", 0))
	respond(w, out, err)
}

// getLease answers the lease on a task as data: the holder's name, since
// when, until when, and whether it still runs — {"lease": null} when none
// sits on it. A concept that is not a task answers 404. Never the token's
// id: the audit's rule for a lease is the answer's.
func (h *Handler) getLease(w http.ResponseWriter, r *http.Request) {
	fact, err := h.svc.ConceptLease(r.Context(), adminToken(r), r.PathValue("slug"), r.PathValue("path"))
	respond(w, leaseView{Lease: fact}, err)
}

// leaseView is the lease route's answer: the fact, or null for none.
type leaseView struct {
	Lease *service.LeaseFact `json:"lease"`
}

// search runs a search the way memory_search does, with the admin token as
// the caller: its bundle restriction holds in both search modes through the
// one filter they share, whether or not the request names a bundle. The
// service logs the search like any other, as a memory_search call.
func (h *Handler) search(w http.ResponseWriter, r *http.Request) {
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
		return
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

// statusView is the installation's configuration state as the console shows
// it on its first screen.
type statusView struct {
	// Embeddings is false when no provider is configured: search then runs
	// full-text only.
	Embeddings bool `json:"embeddings"`
	// EpisodesWaiting is how many episodes wait in the consolidation queue,
	// over every bundle.
	EpisodesWaiting int `json:"episodes_waiting"`
	// StaleEmbeddings counts the chunks that carry a vector another model
	// made than the configured one: not ranked until `capsa index` has made
	// them again.
	StaleEmbeddings int `json:"stale_embeddings"`
	// Reranker is the configured reranker's name, "" when there is none: the
	// console offers "rerank on" only when the server has one.
	Reranker string `json:"reranker,omitempty"`
	// ChunksIndexed is how many chunks carry a vector of the configured
	// identity, ChunksTotal every chunk: the progress of the indexing.
	ChunksIndexed int64 `json:"chunks_indexed"`
	ChunksTotal   int64 `json:"chunks_total"`
	// Bundles is the indexing of each bundle, by slug: its concepts, its
	// chunks, the indexed and the pending ones — answered to `?rows=1`
	// alone: the listing walks every chunk, and the poll asks the totals
	// without it. ChunksIndexed and ChunksTotal are the same counts, and the
	// rows add up to them.
	Bundles []service.IndexingRow `json:"bundles,omitempty"`
	// Memory is capsa's own process — the heap in use and the resident size,
	// in bytes. capsa reads no state from the engine; its memory is the
	// engine's own to report.
	Memory memoryView `json:"memory"`
}

// memoryView is the process's memory as two numbers: never a path.
type memoryView struct {
	HeapInUse uint64 `json:"heap_in_use_bytes"`
	Resident  uint64 `json:"resident_bytes"`
}

// processMemory reads the heap in use and the resident size (VmRSS of
// /proc/self/status, in bytes; zero where there is no /proc).
func processMemory() memoryView {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	view := memoryView{HeapInUse: ms.HeapInuse}
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return view
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if !strings.HasPrefix(line, "VmRSS:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			if kb, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
				view.Resident = kb * 1024
			}
		}
	}
	return view
}

// status reports whether vector search is available, how many episodes wait,
// how many chunks carry a stale vector, the indexing — the chunks with a
// vector of the configured identity over all of them — and the process's
// memory. The screen polls it bare: two counts, no walk over the chunks.
// `?rows=1` adds a row a bundle, the listing that walks every chunk (75 ms
// at 1,003 chunks), which the screen asks on a mount and on a refresh alone.
// It is whole-installation data: a bundle-restricted token reads a bundle's
// row on /bundles, which shows it its bundles alone. capsa stores plaintext
// and nothing seals: there is no content state to report.
func (h *Handler) status(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	waiting, err := h.svc.WaitingEpisodes(r.Context())
	if err != nil {
		respond(w, nil, err)
		return
	}
	stale, err := h.svc.StaleEmbeddings(r.Context())
	if err != nil {
		respond(w, nil, err)
		return
	}
	indexed, total, err := h.svc.IndexingTotals(r.Context())
	if err != nil {
		respond(w, nil, err)
		return
	}
	view := statusView{Embeddings: h.svc.HasEmbeddings(), EpisodesWaiting: waiting, StaleEmbeddings: stale, Reranker: h.svc.RerankerName(),
		ChunksIndexed: indexed, ChunksTotal: total, Memory: processMemory()}
	if r.URL.Query().Get("rows") == "1" {
		if view.Bundles, err = h.svc.IndexingRows(r.Context()); err != nil {
			respond(w, nil, err)
			return
		}
	}
	respond(w, view, nil)
}

// listEpisodes is the bundle's episode log as the console lists it: the
// newest episodes with their state — waiting, or consolidated with an
// outcome — and the concepts that cite each, plus how many still wait. A
// bundle the token may not read answers not found, through the service.
func (h *Handler) listEpisodes(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Episodes(r.Context(), adminToken(r), r.PathValue("slug"), httpx.QueryInt(r, "limit", 50))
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
	var req struct {
		Episodes []int64  `json:"episodes"`
		Outcome  string   `json:"outcome"`
		Paths    []string `json:"paths"`
		Task     string   `json:"task"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	out, err := h.svc.Consolidate(r.Context(), actorToken(r), slug, req.Episodes, req.Outcome, req.Paths, req.Task)
	respond(w, out, err)
}

func (h *Handler) listTokens(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	out, err := h.svc.ListTokens(r.Context())
	respond(w, map[string]any{"tokens": out}, err)
}

func (h *Handler) createToken(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	var req struct {
		Name    string   `json:"name"`
		Scopes  []string `json:"scopes"`
		Bundles []string `json:"bundles"`
		Tools   []string `json:"tools"` // the token's own tool groups; absent is the installation's
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	plaintext, tok, err := h.svc.CreateTokenWithGroups(r.Context(), adminActor(r), req.Name, req.Scopes, req.Bundles, req.Tools)
	if err != nil {
		respond(w, nil, err)
		return
	}
	out := map[string]any{
		"token": plaintext, "note": "shown once; store it now",
		"name": tok.Name, "scopes": tok.Scopes, "bundles": tok.BundleIDs, "id": tok.ID,
	}
	if tok.ToolGroups != nil {
		out["tools"] = tok.ToolGroups // absent: the token has the installation's groups
	}
	httpx.WriteJSON(w, http.StatusCreated, out)
}

func (h *Handler) revokeToken(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	respond(w, map[string]string{"revoked": r.PathValue("id")}, h.svc.RevokeToken(r.Context(), adminActor(r), r.PathValue("id")))
}

func (h *Handler) stats(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	out, err := h.svc.Stats(r.Context())
	respond(w, out, err)
}

// ---------------------------------------------------------------------------
// Lint, tasks and skills: the other transport over the same service. The
// MCP tools are the contract; these routes answer the same shapes, so the
// console and a script see what an agent sees. A read goes to the service,
// which answers a bundle the token may not read as not found; a write does
// not create a bundle (POST /bundles does), is refused with 403 for a
// foreign one, and runs under "admin:<token name>".
// ---------------------------------------------------------------------------

func (h *Handler) lintBundle(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	out, err := h.svc.LintBundle(r.Context(), adminToken(r), slug, okf.LintOptions{})
	respond(w, out, err)
}

// lintFix applies the safe fixes of a stored bundle: a dry run unless the
// body says apply, which stores a new version of each fixed concept.
func (h *Handler) lintFix(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req struct {
		Apply bool `json:"apply"`
	}
	if r.ContentLength != 0 {
		if err := httpx.ReadJSON(r, &req); err != nil {
			respond(w, nil, err)
			return
		}
	}
	report, fixed, err := h.svc.FixBundle(r.Context(), actorToken(r), slug, req.Apply)
	if err != nil {
		respond(w, nil, err)
		return
	}
	respond(w, lintFixView{LintReport: *report, Fixes: fixed}, nil)
}

// lintFixView is the report after the run and what it changed (or would).
type lintFixView struct {
	service.LintReport
	Fixes []service.FixedConcept `json:"fixes"`
}

func (h *Handler) listTasks(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	q := r.URL.Query()
	out, next, err := h.svc.ListTasks(r.Context(), adminToken(r), slug, service.TaskFilter{
		Status: q.Get("status"), Prefix: q.Get("prefix"), Limit: httpx.QueryInt(r, "limit", 0), Cursor: q.Get("cursor"),
	})
	respond(w, map[string]any{"tasks": out, "next_cursor": next}, err)
}

func (h *Handler) createTask(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	// The service's TaskInput has no JSON names of its own; the body is the
	// task_create tool's arguments.
	var req struct {
		service.TaskInput
		DependsOn []string `json:"depends_on"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	req.TaskInput.DependsOn = req.DependsOn
	v, err := h.svc.TaskCreate(r.Context(), actorToken(r), slug, req.TaskInput)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"bundle": v.Bundle, "path": v.Path, "title": v.Title, "status": v.Status, "version": v.Version,
	})
}

// claimNextTask takes the next ready task of the bundle for the admin token;
// task is null when nothing is ready, as the tool answers.
func (h *Handler) claimNextTask(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req struct {
		Prefix string `json:"prefix"`
		Holder string `json:"holder"`
	}
	if r.ContentLength != 0 {
		if err := httpx.ReadJSON(r, &req); err != nil {
			respond(w, nil, err)
			return
		}
	}
	task, err := h.svc.ClaimNextTask(service.WithCaller(r.Context(), entryCaller()), actorToken(r), slug, req.Prefix, req.Holder)
	respond(w, map[string]any{"task": task}, err)
}

// taskRef is the body of a transition: the task, and what the transition
// takes with it — the holder of a claim, the reason of a failure.
type taskRef struct {
	Path   string `json:"path"`
	Holder string `json:"holder"`
	Reason string `json:"reason"`
	// Text is the note the journal's route appends: where a worker stopped.
	Text string `json:"text"`
}

// taskOf reads the body of a transition; the task's path is required.
func taskOf(w http.ResponseWriter, r *http.Request) (taskRef, bool) {
	var req taskRef
	if r.ContentLength != 0 {
		if err := httpx.ReadJSON(r, &req); err != nil {
			respond(w, nil, err)
			return req, false
		}
	}
	if req.Path == "" {
		httpx.WriteError(w, http.StatusBadRequest, "the body needs the task's path")
		return req, false
	}
	return req, true
}

func (h *Handler) claimTask(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	req, ok := taskOf(w, r)
	if !ok {
		return
	}
	task, err := h.svc.ClaimTask(service.WithCaller(r.Context(), entryCaller()), actorToken(r), slug, req.Path, req.Holder)
	respond(w, task, err)
}

// listTaskNotes reads a page of a task's journal, newest first: where the
// workers before stopped. A note is a node behind the task — the owner's
// choice was open, and that is the default taken (the store's,
// task_notes.go). The page is limit rows (store.TaskNotePage) after the
// note before (0: the head); next_before is the id of the page's last note
// when more follow, absent on the last page.
func (h *Handler) listTaskNotes(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	path := q.Get("path")
	if path == "" {
		httpx.WriteError(w, http.StatusBadRequest, "the query needs the task's path")
		return
	}
	var before int64
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			httpx.WriteError(w, http.StatusBadRequest, "before is the id of a note: a whole number")
			return
		}
		before = n
	}
	notes, next, err := h.svc.TaskNotesPage(r.Context(), adminToken(r), r.PathValue("slug"), path,
		service.TaskNotesInput{Before: before, Limit: httpx.QueryInt(r, "limit", 0)})
	if err != nil {
		respond(w, nil, err)
		return
	}
	if notes == nil {
		notes = []store.TaskNote{} // an empty journal is a list, not null
	}
	if next > 0 {
		respond(w, map[string]any{"notes": notes, "next_before": next}, nil)
		return
	}
	respond(w, map[string]any{"notes": notes}, nil)
}

// addTaskNote appends a note to a task's journal under the admin actor: 201
// with the note's id and the time the server wrote it. The lease rule holds
// as on every write of a task (journal 021): the admin token holds no lease
// here unless it claimed the task itself, so a live lease of another token
// refuses the note (409) naming the holder and the end.
func (h *Handler) addTaskNote(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	req, ok := taskOf(w, r)
	if !ok {
		return
	}
	note, err := h.svc.NoteTask(r.Context(), actorToken(r), slug, req.Path, req.Text)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"bundle": slug, "path": req.Path, "note": note})
}

func (h *Handler) renewTask(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	req, ok := taskOf(w, r)
	if !ok {
		return
	}
	task, err := h.svc.RenewTask(service.WithCaller(r.Context(), entryCaller()), actorToken(r), slug, req.Path, req.Holder)
	respond(w, task, err)
}

// transition runs one of the three closers: complete, fail (with its
// reason) and release. It answers what changed: the status and the version.
func (h *Handler) transition(w http.ResponseWriter, r *http.Request, run func(context.Context, *store.Token, string, string) (*service.ConceptView, error)) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	req, ok := taskOf(w, r)
	if !ok {
		return
	}
	v, err := run(r.Context(), actorToken(r), slug, req.Path)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"bundle": v.Bundle, "path": v.Path, "status": v.Status, "version": v.Version})
}

func (h *Handler) completeTask(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, func(ctx context.Context, tok *store.Token, slug, path string) (*service.ConceptView, error) {
		return h.svc.CompleteTask(ctx, tok, slug, path, "")
	})
}

func (h *Handler) failTask(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	req, ok := taskOf(w, r)
	if !ok {
		return
	}
	v, err := h.svc.FailTask(r.Context(), actorToken(r), slug, req.Path, "", req.Reason)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"bundle": v.Bundle, "path": v.Path, "status": v.Status, "version": v.Version})
}

func (h *Handler) releaseTask(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, func(ctx context.Context, tok *store.Token, slug, path string) (*service.ConceptView, error) {
		return h.svc.ReleaseTask(ctx, tok, slug, path, "")
	})
}

// cancelTask and reopenTask are the board's two transitions (journal 027):
// an open task is cancelled and a closed one reopened by any admin token; a
// claimed one is cancelled by the token that holds it.
func (h *Handler) cancelTask(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, func(ctx context.Context, tok *store.Token, slug, path string) (*service.ConceptView, error) {
		return h.svc.CancelTask(ctx, tok, slug, path, "")
	})
}

func (h *Handler) reopenTask(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, func(ctx context.Context, tok *store.Token, slug, path string) (*service.ConceptView, error) {
		return h.svc.ReopenTask(ctx, tok, slug, path, "")
	})
}

// reorderTask moves a task in the board's order (P3g): the body names the
// task's path and the rank it takes, or the path and the task it goes
// before. The admin API alone arranges the queue: agents honour it. Answers
// the rank and how many tasks of the column were renumbered to make room.
func (h *Handler) reorderTask(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req struct {
		Path   string  `json:"path"`
		Rank   *int64  `json:"rank"`
		Before *string `json:"before"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	if req.Path == "" {
		httpx.WriteError(w, http.StatusBadRequest, "the body needs the task's path")
		return
	}
	out, err := h.svc.ReorderTask(r.Context(), actorToken(r), slug, req.Path, service.ReorderInput{Rank: req.Rank, Before: req.Before})
	respond(w, out, err)
}

func (h *Handler) listSkills(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	out, err := h.svc.ListSkills(r.Context(), adminToken(r), slug)
	respond(w, map[string]any{"skills": out}, err)
}

func (h *Handler) getSkill(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	out, err := h.svc.GetSkill(r.Context(), adminToken(r), slug, r.PathValue("name"))
	respond(w, out, err)
}

// putSkill stores a skill: 201 when created, 200 for a new version. The
// token needs the skills scope as well as admin: admin does not imply it,
// and the service refuses without it.
func (h *Handler) putSkill(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req struct {
		Description     string `json:"description"`
		Body            string `json:"body"`
		ExpectedVersion int    `json:"expected_version"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	v, created, err := h.svc.PutSkill(r.Context(), actorToken(r), slug, r.PathValue("name"), req.Description, req.Body, req.ExpectedVersion)
	if err != nil {
		respond(w, nil, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, map[string]any{
		"bundle": v.Bundle, "path": v.Path, "name": r.PathValue("name"), "version": v.Version, "created": created,
	})
}

func (h *Handler) deprecateSkill(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := h.existingBundle(r, slug); err != nil {
		respond(w, nil, err)
		return
	}
	var req struct {
		Name         string `json:"name"`
		SupersededBy string `json:"superseded_by"`
	}
	if err := httpx.ReadJSON(r, &req); err != nil {
		respond(w, nil, err)
		return
	}
	if req.Name == "" {
		httpx.WriteError(w, http.StatusBadRequest, "the body needs the skill's name")
		return
	}
	v, err := h.svc.DeprecateSkill(r.Context(), actorToken(r), slug, req.Name, req.SupersededBy)
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"bundle": v.Bundle, "path": v.Path, "status": v.Status, "superseded_by": v.SupersededBy, "version": v.Version,
	})
}

// actorToken is the admin token under the name every write through the admin
// API is audited and versioned with: "admin:<name>".
func actorToken(r *http.Request) *store.Token {
	tok := *adminToken(r)
	tok.Name = adminActor(r)
	return &tok
}

// entryCaller is what a task route names as who is calling (P3c): the entry
// itself — a claim through the admin API is held from admin-api; the session
// and the machine stay unknown. The route puts it on the request's context.
func entryCaller() service.Caller {
	return service.Caller{Harness: "admin-api"}
}

// wholeInstallation writes the refusal for the routes that show every
// bundle's data when the admin token is restricted to some bundles.
func wholeInstallation(w http.ResponseWriter, r *http.Request) bool {
	if tok := adminToken(r); tok != nil && len(tok.BundleIDs) > 0 {
		httpx.WriteError(w, http.StatusForbidden, "this admin token is restricted to specific bundles; statistics, logs, tokens and bundle creation need an unrestricted admin token")
		return false
	}
	return true
}

// allowed checks the token's bundle restriction against a bundle named by
// its slug (ErrNoBundle when there is no such bundle).
func (h *Handler) allowed(r *http.Request, slug string) error {
	tok := adminToken(r)
	if tok == nil || len(tok.BundleIDs) == 0 {
		return nil
	}
	bundles, err := h.svc.ListBundles(r.Context())
	if err != nil {
		return fmt.Errorf("check the bundle restriction: %w", err)
	}
	for i := range bundles {
		b := &bundles[i]
		if b.Slug == slug {
			if tok.AllowsBundle(b.ID) {
				return nil
			}
			return fmt.Errorf("%w: %s", service.ErrForbidden, slug)
		}
	}
	return fmt.Errorf("%w: %s", service.ErrNoBundle, slug)
}

// existingBundle checks the token's bundle restriction against a bundle named
// by its slug for a write through the admin API, which unlike memory_put does
// not create a bundle on first use: ErrNoBundle when there is no such bundle,
// ErrForbidden for one outside a restricted token's list.
func (h *Handler) existingBundle(r *http.Request, slug string) error {
	if err := h.allowed(r, slug); err != nil {
		return err
	}
	if tok := adminToken(r); tok != nil && len(tok.BundleIDs) > 0 {
		return nil // allowed found the bundle
	}
	bundles, err := h.svc.ListBundles(r.Context())
	if err != nil {
		return fmt.Errorf("check the bundle restriction: %w", err)
	}
	for i := range bundles {
		if bundles[i].Slug == slug {
			return nil
		}
	}
	return fmt.Errorf("%w: %s", service.ErrNoBundle, slug)
}

// adminToken is the token the request was authenticated with: it carries the
// admin scope, and its bundle restriction, when it has one, still applies.
func adminToken(r *http.Request) *store.Token {
	return bearer.From(r.Context())
}

// adminActor names the token in the audit log.
func adminActor(r *http.Request) string {
	if tok := bearer.From(r.Context()); tok != nil {
		return "admin:" + tok.Name
	}
	return "admin"
}

// respond writes the value or the error in its HTTP shape.
func respond(w http.ResponseWriter, v any, err error) {
	if err == nil {
		httpx.WriteJSON(w, http.StatusOK, v)
		return
	}
	httpx.WriteError(w, errorStatus(err), err.Error())
}

// errorStatus is the HTTP status of a service's error: ErrNoBundle and
// ErrNotFound 404, ErrForbidden 403, the invalid ones 400, the conflicts
// 409 — ErrLeaseHeld is a task write refused by another token's live lease —
// and 500 for one this package does not know, so add it here with the method.
func errorStatus(err error) int {
	status := http.StatusInternalServerError
	if code, ok := httpx.StatusCodeOf(err); ok {
		status = code // 413 for an oversized body, 422 for a malformed one
	}
	switch {
	case errors.Is(err, service.ErrNoBundle), errors.Is(err, store.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, service.ErrForbidden):
		status = http.StatusForbidden
	case errors.Is(err, service.ErrInvalidConcept), errors.Is(err, service.ErrInvalidPath),
		errors.Is(err, service.ErrInvalidScope), errors.Is(err, service.ErrInvalidQuery),
		errors.Is(err, service.ErrInvalidTask), errors.Is(err, service.ErrNotATask),
		errors.Is(err, service.ErrTaskNotReady), errors.Is(err, service.ErrInvalidSkill),
		errors.Is(err, service.ErrNotASkill), errors.Is(err, service.ErrInvalidInbox),
		errors.Is(err, service.ErrInvalidConsolidation), errors.Is(err, service.ErrInvalidDerivedFrom),
		errors.Is(err, service.ErrInvalidMode), errors.Is(err, service.ErrInvalidToolGroup):
		status = http.StatusBadRequest
	case errors.Is(err, service.ErrExists), errors.Is(err, service.ErrTaskClaimed),
		errors.Is(err, service.ErrTaskNotClaimed), errors.Is(err, service.ErrLeaseExpired),
		errors.Is(err, store.ErrLeaseHeld),
		errors.Is(err, service.ErrVersionConflict), errors.Is(err, service.ErrHumanReviewed):
		status = http.StatusConflict
	}
	if status == http.StatusInternalServerError && strings.Contains(err.Error(), "unique constraint") {
		status = http.StatusConflict
	}
	return status
}
