package api

import (
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/service"
)

// The installation's status and statistics as the console's first screen
// reads them: whole-installation data, refused to a bundle-restricted token.

// statusView is the installation's configuration state as the console shows
// it on its first screen.
type statusView struct {
	// Embeddings is false when no provider is configured: search then runs
	// full-text only.
	Embeddings bool `json:"embeddings"`
	// ProviderError is why the embeddings provider did not embed in the last
	// indexing pass of this process: the class of the pass's first refusal,
	// one of embed.Classes — a class and never a message, which can echo a
	// key or an address. Absent when the last pass embedded everything it
	// tried, and until a pass has run here. Embeddings says a provider is
	// configured; this says whether it embeds.
	ProviderError embed.FailureClass `json:"provider_error,omitempty"`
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
// memory, and — when the provider refused something in the last indexing
// pass — why it did not embed: a class, never a message. The screen polls it
// bare: two counts, no walk over the chunks.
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
	view := statusView{Embeddings: h.svc.HasEmbeddings(), ProviderError: h.svc.ProviderFailure(), EpisodesWaiting: waiting, StaleEmbeddings: stale,
		Reranker: h.svc.RerankerName(), ChunksIndexed: indexed, ChunksTotal: total, Memory: processMemory()}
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
