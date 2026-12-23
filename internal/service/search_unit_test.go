package service

import (
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The search holds what its twenty methods read, and never the service: the type search is declared once and no
// field of it is *Service, no body of its five files names a value svc, and each of the eight calls that cross into
// another family is read on a field whose type is an interface of that one method — the six declared in the files
// beside the body that reads each, and the tokens' bundleResolver, reused. Twenty methods stand on *search and three
// on *Service beside its one forwarder. This is a unit test: it reads the source and starts no server. The five files are
// named and each is asserted parsed, so a guard on an empty set would not pass.
func TestTheSearchHoldsWhatItReads(t *testing.T) {
	const search = "search"
	// A call that crosses: the field it is read on and the interface of that field (crosses_unit_test.go).
	crosses := map[string]cross{
		"bundle":            {"bundles", "bundleResolver"},
		"embedProvider":     {"providers", "providerSource"},
		"storesOfEveryBase": {"bases", "everyBaseLister"},
		"holdRows":          {"batches", "batchHolder"},
		"holdStore":         {"stores", "storeHolder"},
		"chunkIdentity":     {"identity", "vectorIdentity"},
		"countShown":        {"shown", "shownCounter"},
		"countSearch":       {"counted", "searchCounter"},
	}
	files := []string{"search.go", "search_every.go", "search_legs.go", "search_listing.go", "search_rank.go"}
	structs, interfaces, throughField := map[string]int{}, map[string]int{}, map[string]int{}
	methods, onService := map[string]int{}, map[string]bool{}
	parsed := 0
	for _, name := range files {
		f, err := parser.ParseFile(gotoken.NewFileSet(), name, nil, 0)
		require.NoError(t, err)
		parsed++
		walkDeclarations(t, name, f, []string{search}, crosses, structs, interfaces)
		walkBodies(t, name, f, search, crosses, throughField)
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Recv == nil {
				continue
			}
			switch on := receiverType(fd); on {
			case search:
				methods[on]++
			case "Service":
				onService[fd.Name.Name] = true
			}
		}
	}
	assert.Equal(t, len(files), parsed, "the five files parsed")
	assert.Equal(t, map[string]int{search: 1}, structs, "the type, declared once")
	assert.Equal(t, map[string]int{"providerSource": 1, "everyBaseLister": 1, "batchHolder": 1, "storeHolder": 1,
		"vectorIdentity": 1, "shownCounter": 1, "searchCounter": 1}, interfaces, "the seven interfaces, each declared once")
	assert.Equal(t, map[string]int{"bundle": 1, "embedProvider": 2, "storesOfEveryBase": 1, "holdRows": 2, "holdStore": 1,
		"chunkIdentity": 2, "countShown": 1, "countSearch": 1}, throughField, "each call that crosses is read on the field of its interface")
	assert.Equal(t, map[string]int{search: 20}, methods, "the search's twenty methods on the search")
	assert.Equal(t, map[string]bool{"Search": true, "storesOfEveryBase": true, "holdRows": true, "RefreshSearchStatistics": true}, onService,
		"on the service, in the five files: the one forwarder and three methods of other families")

	// New makes the search and feeds it the service behind its eight interfaces: the settings as New normalized them.
	svc := New(nil, nil, nil, Config{})
	require.NotNil(t, svc.search, "New makes the search")
	for name, fed := range map[string]any{
		"providers": svc.search.providers, "bundles": svc.search.bundles, "bases": svc.search.bases,
		"batches": svc.search.batches, "stores": svc.search.stores, "identity": svc.search.identity,
		"shown": svc.search.shown, "counted": svc.search.counted,
	} {
		assert.Same(t, svc, fed, "New feeds the search the service for %s", name)
	}
	assert.Equal(t, defaultRerankCandidates, svc.search.rerankCandidates, "the settings as New normalized them")
	assert.False(t, svc.search.perBase, "no base lives in a database of its own here")
}
