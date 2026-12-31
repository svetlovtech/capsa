package service

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Unit: the counting of a search's order by type and by the first folder — no server, a slice of hits.
func TestFacetsOfCountsTheOrderByTypeAndByFolder(t *testing.T) {
	hit := func(typ, path string) store.Hit { return store.Hit{Type: typ, Path: path} }
	hits := []store.Hit{
		hit("Playbook", "deploy/alpha"), hit("Note", "notes/one"), hit("Playbook", "deploy/beta"),
		hit("Note", "deploy/gamma"), hit("Service", "runbook"), hit("Playbook", "notes/two"),
	}
	got := facetsOf(hits)
	// The greater count first, the key's order among equals.
	require.Equal(t, []Facet{{Key: "Playbook", N: 3}, {Key: "Note", N: 2}, {Key: "Service", N: 1}}, got.ByType)
	require.Equal(t, []Facet{{Key: "deploy", N: 3}, {Key: "notes", N: 2}, {Key: FolderRoot, N: 1}}, got.ByFolder,
		"a path of one segment stands at the root of its bundle")

	// The first FacetsCandidates alone: what stands after them is not counted.
	many := make([]store.Hit, 0, FacetsCandidates+1)
	for i := range FacetsCandidates {
		many = append(many, hit("Note", "notes/n"+strconv.Itoa(i)))
	}
	many = append(many, hit("Playbook", "deploy/x"))
	got = facetsOf(many)
	require.Equal(t, []Facet{{Key: "Note", N: FacetsCandidates}}, got.ByType)
	require.Equal(t, []Facet{{Key: "notes", N: FacetsCandidates}}, got.ByFolder)

	// Nothing counted is an array, never null.
	got = facetsOf(nil)
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	assert.JSONEq(t, `{"by_type":[],"by_folder":[]}`, string(raw))
}

// Unit: a pool is at least as wide as the facets a search asked for, in every mode and under every reranker.
func TestCandidateWidthIsTheFacetsWidthWhenAsked(t *testing.T) {
	s := &search{maxLimit: 50, rerankCandidates: 20}
	q := &Query{}
	assert.Equal(t, 40, s.candidateWidth(modeFTS, q, 10), "four times the limit when nothing wider is asked")
	q.Facets = true
	assert.Equal(t, FacetsCandidates, s.candidateWidth(modeFTS, q, 10))
	assert.Equal(t, FacetsCandidates, s.candidateWidth(ModeVector, q, 10))
	assert.Equal(t, FacetsCandidates, s.candidateWidth(modeFTS, q, 0), "the default limit is no narrower")
}
