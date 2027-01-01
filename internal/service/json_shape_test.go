package service

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tools and the admin API speak snake_case in both directions (`trust_tier`, `lease_expires_at`,
// `depends_on`): a result struct that carries only `db` tags answers with its Go field names, and an
// input struct without tags drops what was sent to it. This test finds every struct that crosses JSON —
// the parameters and the results of the exported functions of the service and of the repository, through
// slices, pointers, maps and embedded fields — and holds each to one shape.

// snakeKey is a JSON key as every answer spells them.
var snakeKey = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// neverJSON are types that stay between the service and the repository: rows, the signals the
// repository answers the service with, and the values the service builds in code to ask it something.
// They carry text, or are never handed to a transport, so they are given no JSON shape on purpose; a
// transport that needs one of them gets a view built for it (ConceptView, service.Hit, TaskView,
// LeaseView). A new entry needs a reason of the same kind; an entry that leaves needs its tags.
var neverJSON = map[string]string{
	"store.Concept":           "a concept row: the service builds ConceptView from it",
	"store.PendingChunk":      "a chunk the indexer embeds: its text goes to the provider, not to a caller",
	"store.ConceptContent":    "the files of a bundle, for the exporter and the edge rebuild",
	"store.Hit":               "a search hit before the service scores it; service.Hit is the answer",
	"store.ImportBase":        "what the versions of a concept say of the imports, for an import to decide by; never a caller's",
	"store.StoredConcept":     "a stored concept's id, version and content hash, for an import to find the files that differ and to write each under the version it read; never a caller's",
	"store.TaskLease":         "a lease row; LeaseView and ClaimedTask are what a caller sees",
	"store.ClaimedTaskRow":    "the queue's lease and path, for the service to finish the claim",
	"store.StaleTask":         "what the janitor writes back",
	"store.TypedConcept":      "a row of the task listing; TaskView is the answer",
	"store.DependencyEdge":    "a depends_on edge with its status; ListTasks folds it into TaskView",
	"store.ChunkInput":        "a chunk to store, built by the service: its text goes to the embedding provider",
	"store.AssetListQuery":    "the page of a base's assets asked of the repository: a state, a connection and a cursor; the service builds it from the route's parameters",
	"store.AssetListPage":     "one page of that listing as the repository answers it; the service folds it into the view the route answers",
	"store.ChunkKey":          "where a pass over the pending chunks resumes: a chunk's place, built by the service",
	"store.LinkPos":           "where a page of a concept's links resumes — the way, the kind and the path of its last link; the tool builds it from its opaque cursor and no transport answers it",
	"store.Filter":            "the parameters of the searches' WHERE clause, built by the service",
	"store.TypedQuery":        "the page of a typed listing, built by the service",
	"store.TreeQuery":         "the tree asked of a bundle: a prefix, a depth, a cursor and a limit; the service builds it from the route's parameters",
	"store.JournalReadsQuery": "a page of a base's reads asked of the journal: a side, a bundle, a narrowing, keys, a cursor and a limit; the service builds it from the route's parameters",
	"service.ReadsQuery":      "a page of a base's reads as a door was asked for it: built by the service from the route's parameters",
	"store.EvalCasesQuery":    "a page of a base's eval asked of the repository: a base, a filter, a cursor and a limit; the service builds it from the route's parameters",
	"store.EvalCasesCursor":   "where a page of a base's eval stopped: the rank and the id of its last row; the service makes the route's opaque cursor from it",
	"service.EvalQuery":       "a page of a base's eval as a door was asked for it: built by the service from the route's parameters",
	"store.NearPairsQuery":    "a page of a base's duplicates asked of the repository: a base, an identity, a cursor and a limit; the service builds it from the route's parameters",
	"service.DuplicatesQuery": "a page of a base's duplicates as a door was asked for it: built by the service from the route's parameters",
	"store.WriteOptions":      "the conditions of a concept write, built by the service",
	"store.AuditRow":          "what a write records with itself, built by the service",
	"store.TaskRank":          "a renumber's row — the rank a task had and the one it takes; the service applies it and the reorder's row carries a count",
	"store.WholeLabelRead":    "the list of capsa's whole-label reads: the doctor and the test of the product's paths read it, and the doctor says it in its own words",
	"store.UnboundedScan":     "a line of the engine's diagnostics, read by the doctor and by the tests; the doctor keeps the engine's text",
	"store.MissingIndex":      "a line of the engine's diagnostics, read by the doctor and by the tests; the doctor keeps the engine's text",
	"service.Config":          "the constructor's configuration, built in code",
	"service.ReorderInput":    "a reorder's two ways — a rank, or the task it goes before; the admin route decodes its own body and builds it",
	"service.GraphOptions":    "what a view asks of the map; the admin route reads its limit, and whether it asks for the near edges, from the query and builds it",
	"store.ChangeTick":        "an audit row's when, kind and actor, for the pulse's counts; the service builds its ChangeDays from it",
	"store.QueryTick":         "a query-log row's when, latency, result count, bundle and token — never its text — for the pulse's counts; the service builds its QueryHours from it",
	"store.GraphNode":         "a concept's row for the map, with its counts; the service builds its GraphNode from it",
	"store.GraphLink":         "a link between two concepts' ids; the service's GraphLink, by paths, is the answer",
	"store.GraphOptions":      "what a view asks of the link graph's read; the service builds it",
	"store.GraphNearEdge":     "a near edge between two concepts' ids, with the identity that made it; the service's GraphNearEdge, by paths, is the answer",
	"service.ImportOptions":   "what a caller asks an import to do — flags of a command, never a document",
	"service.SectionView":     "a section's text, its heading and the heading that follows, for the MCP tool that builds its own answer from it",
	"store.ChunkPage":         "the page of a bundle's concepts with their chunks, asked by the service for the vectors' sidecar; nothing marshals it",
	"store.ConceptChunks":     "a concept with its chunks and vectors, read for the sidecar; the service builds the file's lines from it",
	"store.ChunkVector":       "a chunk of a ConceptChunks: its text goes to no caller",
	"store.ConceptVectorsIn":  "a concept's vectors to store, built by the service from the sidecar; nothing marshals it",
	"store.TokenAccount":      "the account a token is made for, as the one read of a request finds it; the service cuts the token's rights by it, and no transport answers it",
	"service.MintRequest":     "what a caller asks the mint: the admin route decodes its own body and builds it, the command line its flags; never a document",
	"store.LiteralConcept":    "a concept the literal search's walk reads, with its stored file, to cut its lines; the page's lines are the answer",
	"service.ConceptWrite":    "one concept of a list PutConcepts stores: its path, its file and the options of its write — the tool decodes its own items and builds it; no transport marshals it",
}

// pkgSource is a package as this test reads it: its structs by type name, and the types named in the
// parameters and the results of its exported functions and methods.
type pkgSource struct {
	structs map[string]*ast.StructType
	params  []ast.Expr
	results []ast.Expr
}

func readPackage(t *testing.T, dir string) *pkgSource {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	src := &pkgSource{structs: map[string]*ast.StructType{}}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(gotoken.NewFileSet(), dir+"/"+e.Name(), nil, 0)
		require.NoError(t, err)
		src.add(f)
	}
	return src
}

func (src *pkgSource) add(f *ast.File) {
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			if d.Tok != gotoken.TYPE {
				continue
			}
			for _, spec := range d.Specs {
				if ts, ok := spec.(*ast.TypeSpec); ok {
					if st, ok := ts.Type.(*ast.StructType); ok {
						src.structs[ts.Name.Name] = st
					}
				}
			}
		case *ast.FuncDecl:
			if !d.Name.IsExported() {
				continue
			}
			if d.Type.Params != nil {
				for _, p := range d.Type.Params.List {
					src.params = append(src.params, p.Type)
				}
			}
			if d.Type.Results != nil {
				for _, r := range d.Type.Results.List {
					src.results = append(src.results, r.Type)
				}
			}
		}
	}
}

// named strips the pointers, slices, maps and ellipses off an expression and
// returns the package-qualified struct it names.
func named(x ast.Expr, self string) (string, bool) {
	switch e := x.(type) {
	case *ast.StarExpr:
		return named(e.X, self)
	case *ast.ParenExpr:
		return named(e.X, self)
	case *ast.ArrayType:
		return named(e.Elt, self)
	case *ast.Ellipsis:
		return named(e.Elt, self)
	case *ast.MapType:
		return named(e.Value, self)
	case *ast.Ident:
		return self + "." + e.Name, true
	case *ast.SelectorExpr:
		if p, ok := e.X.(*ast.Ident); ok {
			return p.Name + "." + e.Sel.Name, true
		}
	}
	return "", false
}

func isBytes(e ast.Expr) bool {
	arr, ok := e.(*ast.ArrayType)
	if !ok {
		return false
	}
	el, ok := arr.Elt.(*ast.Ident)
	return ok && (el.Name == "byte" || el.Name == "uint8")
}

func splitQualifiedName(q string) (pkg, name string) {
	pkg, name, _ = strings.Cut(q, ".")
	return pkg, name
}

// jsonTypes walks from the parameters and the results of the exported functions to every struct of
// the given packages they reach — through the exported and the embedded fields, what encoding/json reads and writes.
func jsonTypes(pkgs map[string]*pkgSource) []string {
	var out []string
	seen := map[string]bool{}
	var push func(x ast.Expr, self string)
	push = func(x ast.Expr, self string) {
		q, ok := named(x, self)
		if !ok || seen[q] {
			return
		}
		pkg, name := splitQualifiedName(q)
		if pkgs[pkg] == nil || pkgs[pkg].structs[name] == nil {
			return // not a struct of ours: a builtin, an error, another package's type
		}
		seen[q] = true
		out = append(out, q)
		for _, f := range pkgs[pkg].structs[name].Fields.List {
			if len(f.Names) == 0 || f.Names[0].IsExported() {
				push(f.Type, pkg) // what encoding/json reads and writes: exported and embedded fields
			}
		}
	}
	for self, src := range pkgs {
		for _, x := range src.params {
			push(x, self)
		}
		for _, r := range src.results {
			push(r, self)
		}
	}
	return out
}

// shapeProblems lists the fields of the JSON types that break the rule: an exported field without a
// snake_case `json` key, and a []byte that would go out as base64 (a JSON column is json.RawMessage).
// `-` opts a field out, and neverJSON opts a whole type out.
func shapeProblems(pkgs map[string]*pkgSource, never map[string]string) []string {
	var bad []string
	for _, q := range jsonTypes(pkgs) {
		if _, optOut := never[q]; optOut {
			continue
		}
		pkg, name := splitQualifiedName(q)
		for _, f := range pkgs[pkg].structs[name].Fields.List {
			if len(f.Names) == 0 || !f.Names[0].IsExported() {
				continue // embedded, or unexported: encoding/json names neither
			}
			field := q + "." + f.Names[0].Name
			var tag reflect.StructTag
			if f.Tag != nil {
				raw, err := strconv.Unquote(f.Tag.Value)
				if err != nil {
					bad = append(bad, fmt.Sprintf("%s: the struct tag does not parse: %v", field, err))
					continue
				}
				tag = reflect.StructTag(raw)
			}
			key, _, _ := strings.Cut(tag.Get("json"), ",")
			switch {
			case key == "-":
			case !snakeKey.MatchString(key):
				bad = append(bad, fmt.Sprintf("%s: json tag %q, want a snake_case key", field, tag.Get("json")))
			case isBytes(f.Type):
				bad = append(bad, field+": []byte goes out as base64; a JSON column is json.RawMessage")
			}
		}
	}
	return bad
}

func TestJSONTypesHaveASnakeCaseShape(t *testing.T) {
	pkgs := map[string]*pkgSource{"service": readPackage(t, "."), "store": readPackage(t, "../store")}
	require.NotNil(t, pkgs["store"].structs["ConceptSummary"], "the repository's source was read")
	require.NotNil(t, pkgs["service"].structs["ConceptView"], "the service's source was read")

	reached := jsonTypes(pkgs)
	for _, want := range []string{"store.ConceptSummary", "store.Neighbor", "store.AuditEntry", "store.Bundle", "service.ConceptView",
		"service.ClaimedTask", "service.TaskInput", "service.TaskFilter", "service.Query", "service.Edit", "store.Token"} {
		require.Contains(t, reached, want, "a type that crosses JSON must be among the parameters and the results")
	}
	require.Empty(t, shapeProblems(pkgs, neverJSON), "types without a snake_case JSON shape")
}

// The rule itself, on a package written for it: a parameter is walked like a
// result, an interface parameter is nobody's, and an opted-out type is left
// alone.
func TestJSONShapeRule(t *testing.T) {
	src := &pkgSource{structs: map[string]*ast.StructType{}}
	f, err := parser.ParseFile(gotoken.NewFileSet(), "shape.go", []byte("package shape\n"+`
	type Row struct {
		OK      string   `+"`json:\"ok\"`"+`
		Spare   string   `+"`json:\"spare,omitempty\"`"+`
		Hidden  string   `+"`json:\"-\"`"+`
		Raw     []byte   `+"`json:\"raw\"`"+`
		Camel   string   `+"`json:\"camelCase\"`"+`
		Tagless string
		inner   string
		*Embedded
	}
	type Embedded struct{ Public string }
	type Param struct{ Q string }
	type Unreached struct{ Also string }
	var errNone error
	func New(p *Param, r io.Reader) (*Row, []*Embedded, map[string]Row, error) {
		var row *Row
		var rows []*Embedded
		return row, rows, map[string]Row{}, errNone
	}
	`), 0)
	require.NoError(t, err)
	src.add(f)
	pkgs := map[string]*pkgSource{"shape": src}

	assertShape := require.New(t)
	assertShape.ElementsMatch([]string{fixtureShapeRow, "shape.Param", fixtureShapeEmbedded}, jsonTypes(pkgs),
		"every parameter and result, and the structs embedded in them; io.Reader is another package's, Unreached is nobody's")
	assertShape.Equal([]string{
		"shape.Param.Q: json tag \"\", want a snake_case key",
		"shape.Row.Raw: []byte goes out as base64; a JSON column is json.RawMessage",
		"shape.Row.Camel: json tag \"camelCase\", want a snake_case key",
		"shape.Row.Tagless: json tag \"\", want a snake_case key",
		"shape.Embedded.Public: json tag \"\", want a snake_case key",
	}, shapeProblems(pkgs, map[string]string{}), "OK, Spare and Hidden pass; inner and the embedded field are not named")
	assertShape.Equal([]string{"shape.Param.Q: json tag \"\", want a snake_case key"},
		shapeProblems(pkgs, map[string]string{fixtureShapeRow: "opted out", fixtureShapeEmbedded: "opted out"}))
	assertShape.Empty(shapeProblems(pkgs, map[string]string{fixtureShapeRow: fixtureOut, fixtureShapeEmbedded: fixtureOut, "shape.Param": fixtureOut}))
}

// The input types read what a transport hands them: a TaskInput takes depends_on from a JSON body,
// and the task is created with its dependency.
func TestInputTypesReadJSON(t *testing.T) {
	var in TaskInput
	require.NoError(t, json.Unmarshal([]byte(`{"title":"x","path":"tasks/x","depends_on":["tasks/a","tasks/b"],"body":"b"}`), &in))
	assert.Equal(t, TaskInput{Path: "tasks/x", Title: "x", DependsOn: []string{taskPathA, taskPathB}, Body: "b"}, in)
	var q Query
	require.NoError(t, json.Unmarshal([]byte(`{"text":"q","bundle":"b","type":"Note","tags":["a"],"include_deprecated":true,"limit":3}`), &q))
	assert.Equal(t, Query{Text: "q", Bundle: "b", Type: "Note", Tags: []string{"a"}, IncludeNotCurrent: true, Limit: 3}, q)
	var f TaskFilter
	require.NoError(t, json.Unmarshal([]byte(`{"status":"open","prefix":"tasks","limit":2,"cursor":"tasks/a"}`), &f))
	assert.Equal(t, TaskFilter{Status: "open", Prefix: tasksDir, Limit: 2, Cursor: taskPathA}, f)
	var e Edit
	require.NoError(t, json.Unmarshal([]byte(`{"section":"Notes","content":"x","append":true,"rename":"r"}`), &e))
	assert.Equal(t, Edit{Section: fixtureNotes, Content: "x", Append: true, Rename: "r"}, e)
}
