package service

import (
	"sync"

	"github.com/svetlovtech/capsa/internal/metrics"
)

// The doors a search comes through: the transport that made it — a fixed set, set by the code and never by a
// request. A search the server made on its own (Query.Unlogged) is counted nowhere.
const (
	// DoorMCP is a search of the MCP tool memory_search.
	DoorMCP = "mcp"
	// DoorAdmin is a search of the admin API, the console's playground.
	DoorAdmin = "admin"
	// DoorAPI is a search of /api/v1.
	DoorAPI = "api"
	// DoorOther is a search whose caller named no door.
	doorOther = "other"
)

// The classes of a fallback: why an answer came from another leg than the one asked for. The answer's
// fallback_reason carries the provider's message, which never stands in a metric.
const (
	fallbackNoProvider     = "no_provider"
	fallbackProviderFailed = "provider_failed"
	fallbackVectorFailed   = "vector_failed"
	fallbackWordFailed     = "word_failed"
	fallbackRerankerFailed = "reranker_failed"
	// fallbackRerankerSkipped is the reranker not asked: its breaker stands open after a failure that can change, and
	// the leg's order answers.
	fallbackRerankerSkipped = "reranker_skipped"
	// fallbackProviderSkipped is the provider not asked: its breaker stands open after a failure that can change.
	fallbackProviderSkipped = "provider_skipped"
	// fallbackAsWritten is the normalised words answering no row and the plain index — the text as written —
	// answering in their place (fallbackAsWrittenReason).
	fallbackAsWritten = "words_as_written"
)

// fallbackAsWrittenReason is what an answer of the plain index names: the normalised words found nothing, and the
// text was asked as written of the index over a chunk's text. Its class is fallbackAsWritten.
const fallbackAsWrittenReason = "the normalised words found nothing; asked as written"

// The reasons a lease is released, by what released it.
const (
	releaseExpired   = "expired"
	releaseReleased  = "released"
	releaseCompleted = "completed"
	releaseFailed    = "failed"
)

// searchModes is what the `mode` label of a search takes: every mode an answer names (Result.Mode), whole — a
// word search asked for and one that stood in for the vectors both answer fts.
func searchModes() []string {
	modes := make([]string, 0, 6)
	for _, mode := range []string{modeHybrid, ModeVector, modeFTS} {
		modes = append(modes, mode, mode+rerankSuffix)
	}
	return modes
}

// serviceCounts is the three series the service moves, on the process's registry (internal/metrics).
type serviceCounts struct {
	searches  *metrics.Counters
	fallbacks *metrics.Counters
	releases  *metrics.Counters
}

var (
	countsOnce sync.Once
	counts     serviceCounts
)

// countsOf is the service's series, declared at the first ask: a process with many services — the tests — holds one
// declaration.
func countsOf() *serviceCounts {
	countsOnce.Do(func() {
		m := metrics.Default()
		door := metrics.Label{Name: "door", Values: []string{DoorMCP, DoorAdmin, DoorAPI, doorOther}}
		mode := metrics.Label{Name: "mode", Values: searchModes()}
		counts.searches = m.Counters("capsa_search_requests_total",
			"The searches answered, by the door they came through and by the mode that answered.", door, mode)
		counts.fallbacks = m.Counters("capsa_search_requests_fallback_total",
			"The searches answered by another leg than the one asked for, by door, by mode and by the class of the reason.",
			door, mode, metrics.Label{Name: "reason", Values: []string{fallbackNoProvider, fallbackProviderFailed, fallbackProviderSkipped, fallbackVectorFailed, fallbackWordFailed, fallbackRerankerFailed, fallbackRerankerSkipped, fallbackAsWritten}})
		counts.releases = m.Counters("capsa_lease_releases_total", "The task leases released, by what released them.",
			metrics.Label{Name: "reason", Values: []string{releaseExpired, releaseReleased, releaseCompleted, releaseFailed}})
	})
	return &counts
}

// countSearch counts one answered search by its door and its mode, and its fallback by the class of its reason.
func (s *Service) countSearch(door, mode, fallbackClass string) {
	c := countsOf()
	if door == "" {
		door = doorOther
	}
	c.searches.With(door, mode).Inc()
	if fallbackClass != "" {
		c.fallbacks.With(door, mode, fallbackClass).Inc()
	}
}
