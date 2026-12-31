package eval

import (
	"slices"
	"strings"
)

// The pseudo-relevance feedback of the word leg: the arm `prf-words` of `--arm`. After the word leg's first pass the
// mid-frequency terms of its top k chunks join the query, at most m of them, and the leg is asked again with the
// query so grown — a second BM25 through the product's own word search, no model in it. The term choice is here,
// apart from the asking: what counts is the band a term's document frequency must stand in, and the count.

const (
	// ArmPRFWords is the arm's name.
	ArmPRFWords = "prf-words"
	// PRFChunks is k: the chunks of the first pass, best first, whose terms are the candidates.
	PRFChunks = 5
	// PRFTerms is m: the most terms that join the query.
	PRFTerms = 10
	// PRFBandLow and PRFBandHigh are the band: a term's share of the indexed chunks that hold it must stand within.
	// Below the floor the term is a stopword's — it is in everything, and joins the query to no end; above the
	// ceiling it is a hapax's — it names a chunk or a handful, and the first pass has ranked them already.
	PRFBandLow, PRFBandHigh = 0.005, 0.10
)

// TermDocs is what the store says of the candidates: the chunks the index holds, and how many of them hold each term.
type TermDocs struct {
	Chunks int
	Docs   map[string]int
}

// chooseExpansion is the terms that join the query: among the words of the top k chunks — each chunk's words as the
// index's normaliser made them, apart by spaces — the ones whose share of the indexed chunks stands in the band,
// ranked by how many of the k chunks hold them, then by the share (the rarer first), then by name; never a term the
// query holds already; at most m, in that order. A term counts for a chunk once, however many times it stands in it. A
// chunk of the list beyond k is not read. Nothing is chosen when the store says no chunk is indexed.
func chooseExpansion(query, top []string, td TermDocs, k, m int) []string {
	if td.Chunks < 1 || m < 1 {
		return nil
	}
	own := make(map[string]bool, len(query))
	for _, t := range query {
		own[t] = true
	}
	type seen struct{ chunks, docs int }
	count := make(map[string]seen)
	within := make(map[string]bool) // the terms of the chunk being read
	for _, text := range top[:min(k, len(top))] {
		clear(within)
		for t := range strings.FieldsSeq(text) {
			if own[t] || within[t] {
				continue
			}
			within[t] = true
			c := count[t]
			c.chunks++
			c.docs = td.Docs[t]
			count[t] = c
		}
	}
	type candidate struct {
		term         string
		chunks, docs int
	}
	var band []candidate
	for t, c := range count {
		if share := float64(c.docs) / float64(td.Chunks); c.docs > 0 && share >= PRFBandLow && share <= PRFBandHigh {
			band = append(band, candidate{t, c.chunks, c.docs})
		}
	}
	slices.SortFunc(band, func(a, b candidate) int {
		if a.chunks != b.chunks {
			return b.chunks - a.chunks // in the more chunks of the k first
		}
		if a.docs != b.docs {
			return a.docs - b.docs // then the rarer
		}
		return strings.Compare(a.term, b.term)
	})
	out := make([]string, 0, min(m, len(band)))
	for _, c := range band[:min(m, len(band))] {
		out = append(out, c.term)
	}
	return out
}
