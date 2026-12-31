package api

import (
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/service"
)

// The installation's status and statistics as the console's first screen
// reads them: whole-installation data, refused to a bundle-restricted token.

// statusView is the installation's configuration state as the console shows it on its first screen.
type statusView struct {
	// Embeddings is false when no provider is configured: search then runs on the word index alone.
	Embeddings bool `json:"embeddings"`
	// ProviderError is why the embeddings provider did not embed in the last
	// indexing pass of this process: the class of the pass's first refusal —
	// a class and never a message, which can echo a key or an address. Absent
	// when the last pass embedded everything it tried.
	ProviderError embed.FailureClass `json:"provider_error,omitempty"`
	// StaleEmbeddings counts the chunks that carry a vector another model
	// made than the configured one: not ranked until `capsa index` has made
	// them again.
	StaleEmbeddings int `json:"stale_embeddings"`
	// Reranker is the configured reranker's name, "" when there is none: the console offers "rerank on" only when the server has one.
	Reranker string `json:"reranker,omitempty"`
	// Rerank is the reranker's switch per search mode — words and vector, the two legs a search answers
	// by — for the console to say which answers a configured reranker orders by default, and to send the
	// choice of a request against it. Absent when no reranker is configured: nothing is switched then.
	Rerank *rerankSwitches `json:"rerank,omitempty"`
	// Tools is the installation's tool groups that are on, in the order the README documents them: what CAPSA_TOOLS
	// leaves, for the console to name them. A token's own groups are not among them.
	Tools []string `json:"tools"`
	// ChunksIndexed is how many chunks carry a vector of the configured
	// identity, ChunksTotal every chunk: the progress of the indexing.
	ChunksIndexed int64 `json:"chunks_indexed"`
	ChunksTotal   int64 `json:"chunks_total"`
	// Bundles is the indexing of each bundle, by slug — answered to `?rows=1`
	// alone: the listing walks every chunk, and the poll asks the totals
	// without it. The rows add up to ChunksIndexed and ChunksTotal; a row's
	// `links` is the bundle's own — its edges — and no total adds them up.
	Bundles []service.IndexingRow `json:"bundles,omitempty"`
	// Database is the store's database as the start read it — the server's
	// version and the two extensions — with the ledger read live: identifiers
	// and versions, never an address. Absent when the store names none.
	Database *databaseView `json:"database,omitempty"`
	// AnswerBytes is the ledger of the answers' bytes by tool — the table memory_health answers — over the day
	// in UTC and the seven days it ends: a tool's calls and the encoded bytes of its answers, the greatest week
	// first. Counts alone; absent when no tool answered in the week.
	AnswerBytes []service.AnswerTool `json:"answer_bytes,omitempty"`
	// Memory is capsa's own process — the heap in use and the resident size,
	// in bytes.
	Memory memoryView `json:"memory"`
}

// databaseView is the store's database as the console names it: the server's
// version and the extensions installed in the database, with the schema
// ledger's state read live. No address and no setting name is in it.
type databaseView struct {
	Version    string            `json:"version"`
	Extensions map[string]string `json:"extensions"`
	Ledger     *ledgerView       `json:"ledger"`
}

// ledgerView is the schema ledger against this binary: the versions applied,
// and the ones its next start applies.
type ledgerView struct {
	Applied []int `json:"applied"`
	Pending []int `json:"pending"`
}

// DatabaseFacts is what a start read of the store's database: identifiers and
// versions, never an address.
type DatabaseFacts struct {
	// Version is the database server's number.
	Version string
	// Extensions maps each extension installed in the database to its version.
	Extensions map[string]string
}

// memoryView is the process's memory as two numbers: never a path.
type memoryView struct {
	HeapInUse uint64 `json:"heap_in_use_bytes"`
	Resident  uint64 `json:"resident_bytes"`
}

// rerankSwitches is whether a configured reranker orders the answer of each search mode when a
// request leaves the choice to the server.
type rerankSwitches struct {
	Words  bool `json:"words"`
	Vector bool `json:"vector"`
}

// processMemory reads the heap in use and the resident size (VmRSS of /proc/self/status, in bytes; zero where there is no /proc).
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

// status reports whether vector search is available, how many chunks carry a
// stale vector, the indexing and the process's memory, and, when the
// provider refused something in the last indexing pass, why it did not
// embed: a class, never a message. `?rows=1` adds a
// row a bundle, the listing that walks every chunk, which the screen asks
// on a mount and on a refresh alone. It is whole-installation data: a
// bundle-restricted token reads a bundle's row on /bundles alone.
func (h *Handler) status(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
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
	view := statusView{Embeddings: h.svc.HasEmbeddings(), ProviderError: h.svc.ProviderFailure(), StaleEmbeddings: stale,
		Reranker: h.svc.RerankerName(), Tools: h.svc.Tokens().ToolGroups(), ChunksIndexed: indexed, ChunksTotal: total, Memory: processMemory()}
	if h.database != nil {
		db := &databaseView{Version: h.database.Version, Extensions: h.database.Extensions}
		if db.Extensions == nil {
			db.Extensions = map[string]string{}
		}
		if h.readLedger != nil {
			applied, pending, err := h.readLedger(r.Context())
			if err != nil {
				respond(w, nil, err)
				return
			}
			db.Ledger = &ledgerView{Applied: applied, Pending: pending}
		}
		view.Database = db
	}
	if view.Reranker != "" {
		words, vector := h.svc.RerankSwitches()
		view.Rerank = &rerankSwitches{Words: words, Vector: vector}
	}
	if view.AnswerBytes, err = h.svc.AnswerBytes(r.Context(), nil, time.Now()); err != nil {
		respond(w, nil, err)
		return
	}
	if r.URL.Query().Get("rows") == "1" {
		if view.Bundles, err = h.svc.IndexingRows(r.Context()); err != nil {
			respond(w, nil, err)
			return
		}
	}
	respond(w, view, nil)
}

func (h *Handler) stats(w http.ResponseWriter, r *http.Request) {
	if !wholeInstallation(w, r) {
		return
	}
	out, err := h.svc.Stats(r.Context())
	respond(w, out, err)
}
