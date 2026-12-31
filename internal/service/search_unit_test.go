package service

import (
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The search holds what its twenty-two methods read, and never the service: the type search is declared once and no
// field of it is *Service, no body of its five files names a value svc, and each of the eight calls that cross into
// another family is read on a field whose type is an interface of that one method — the six declared in the files
// beside the body that reads each, and the tokens' bundleResolver, reused — in the twenty-two methods; the one method of
// queryVector, whose parameter is the search's too, is pinned apart (TestQueryVectorTakesTheSearch). Twenty-two methods
// stand on *search, and on *Service the one forwarder alone: the walk over every base and the statistics' refresh
// stand in walk.go. This is a unit test: it reads the source and starts no server. The five files are named and each
// is asserted parsed, so a guard on an empty set would not pass.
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
	// Twenty-two: the reranker's cache added rerankOrdered — the ordered answer made of scores — beside
	// rerank, the ask; the cache stores scores, so making the answer is a step of its own. The count is the
	// pin: a method added without a pin is seen here.
	assert.Equal(t, map[string]int{search: 22}, methods, "the search's twenty-two methods on the search")
	assert.Equal(t, map[string]bool{"Search": true}, onService, "on the service, in the five files: the one forwarder alone")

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
	// The constructor is positional: its two pairs of same-typed neighbours are pinned by their values.
	assert.Equal(t, 50, svc.search.maxLimit, "the maximum before the default — New's own normalized value")
	assert.Equal(t, 8, svc.search.defaultLimit, "the default after the maximum")
	words := New(nil, nil, nil, Config{RerankWords: true})
	assert.True(t, words.search.rerankWords, "rerankWords before rerankVector")
	assert.False(t, words.search.rerankVector, "rerankVector after rerankWords")
	assert.False(t, svc.search.perBase, "no base lives in a database of its own here")
}

// queryVector.of is the one body of the five files whose parameter took the search's type: it takes *search — never *Service —
// and asks the provider once, on the search's field. A unit test: it reads the source and starts no server.
func TestQueryVectorTakesTheSearch(t *testing.T) {
	f, err := parser.ParseFile(gotoken.NewFileSet(), "search_legs.go", nil, 0)
	require.NoError(t, err)
	var of *ast.FuncDecl
	for _, decl := range f.Decls {
		if fd, ok := decl.(*ast.FuncDecl); ok && fd.Recv != nil && receiverType(fd) == "queryVector" && fd.Name.Name == "of" {
			of = fd
		}
	}
	require.NotNil(t, of, "queryVector.of stands in search_legs.go")
	require.Len(t, of.Type.Params.List, 3, "of takes the context, the search and the text")
	star, ok := of.Type.Params.List[1].Type.(*ast.StarExpr)
	require.True(t, ok, "the search is a pointer")
	id, ok := star.X.(*ast.Ident)
	require.True(t, ok, "a named type")
	assert.Equal(t, "search", id.Name, "the search's type, never the service's")
	calls := 0
	ast.Inspect(of.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "embedProvider" {
			return true
		}
		field, ok := sel.X.(*ast.SelectorExpr)
		require.True(t, ok, "embedProvider is read on a field")
		assert.Equal(t, "providers", field.Sel.Name, "the search's field of its interface")
		calls++
		return true
	})
	assert.Equal(t, 1, calls, "the provider is asked once in of — the value is kept, not asked twice")
}
