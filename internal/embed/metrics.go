package embed

import "github.com/svetlovtech/capsa/internal/metrics"

// The outcomes of an ask for vectors: what became of it.
const (
	outcomeStored = "stored"
	outcomeCached = "cached"
	outcomeSplit  = "split"
	outcomeFailed = "failed"
)

// The series of the providers, on the process's registry (internal/metrics): identifiers and counts alone — never
// a text, a model's address or a key. A provider that is not the OpenAI client (the Fake of the tests) counts nothing.
var (
	// requests counts the asks for vectors by their outcome: a batch the provider answered is stored, an ask of
	// the query cache it answered alone is cached, a batch split in halves is split, a batch that failed is failed.
	requests = metrics.Default().Counters("capsa_embeddings_requests_total",
		"The asks for vectors, by their outcome: a batch the provider answered (stored), an ask the query cache answered alone (cached), a batch split in halves (split), a batch that failed (failed).",
		metrics.Label{Name: "outcome", Values: []string{outcomeStored, outcomeCached, outcomeSplit, outcomeFailed}})
	// cacheHits and cacheLookups count the query cache by the vector: its hits, and every lookup of it.
	cacheHits    = metrics.Default().Counters("capsa_query_vector_cache_hits_total", "The query vectors the cache answered.")
	cacheLookups = metrics.Default().Counters("capsa_query_vector_cache_lookups_total", "The query vectors asked of the cache: the hits and the misses.")
)
