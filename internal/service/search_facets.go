package service

import (
	"cmp"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
)

// FacetsCandidates is how many candidates of the order a search's facets are counted over: the first
// two hundred, after the filters — enough to say where the answer lives, and a bound on the walk.
const FacetsCandidates = 200

// FolderRoot is the facet's key for a concept at the root of its bundle: a path of one segment, with
// no folder before it.
const FolderRoot = "(root)"

// Facets are a search's candidates counted by two keys — their type and the first folder of their path:
// where the answer lives, read before a second call narrows to it. Each list is ordered by the count,
// the greater first, and by the key among equals; an empty one is an array.
type Facets struct {
	ByType   []Facet `json:"by_type"`
	ByFolder []Facet `json:"by_folder"`
}

// Facet is one key's count.
type Facet struct {
	Key string `json:"key"`
	N   int    `json:"n"`
}

// facetsOf counts the candidates of a search's order — its state's hits, after its filters and before the
// reranker and the cut to the limit — by their type and by the first folder of their path: the first
// FacetsCandidates, a candidate once.
func facetsOf(hits []store.Hit) *Facets {
	if len(hits) > FacetsCandidates {
		hits = hits[:FacetsCandidates]
	}
	byType := make(map[string]int, 8)
	byFolder := make(map[string]int, 8)
	for i := range hits {
		byType[hits[i].Type]++
		byFolder[folderOf(hits[i].Path)]++
	}
	return &Facets{ByType: countedFacets(byType), ByFolder: countedFacets(byFolder)}
}

// folderOf is the first folder of a path: the part before its first slash. A path of one segment stands
// at the root of its bundle, and counts under FolderRoot.
func folderOf(path string) string {
	if folder, _, found := strings.Cut(path, "/"); found {
		return folder
	}
	return FolderRoot
}

// countedFacets is a count by key as a facet's list: the greater count first, the key's order among equals.
func countedFacets(counts map[string]int) []Facet {
	out := make([]Facet, 0, len(counts))
	for key, n := range counts {
		out = append(out, Facet{Key: key, N: n})
	}
	slices.SortFunc(out, func(a, b Facet) int {
		if a.N != b.N {
			return cmp.Compare(b.N, a.N)
		}
		return strings.Compare(a.Key, b.Key)
	})
	return out
}
