package service

import (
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

	"github.com/stretchr/testify/require"
)

// The tools and the admin API answer in snake_case (`trust_tier`,
// `lease_expires_at`). A result struct that carried only `db` tags broke that
// with its Go field names (`{"Path":…,"Out":true}`), and a JSON column held
// as []byte went out as base64. This test finds every struct an exported
// function of the service or of the repository returns — through results,
// slices, pointers, maps and embedded fields — and holds each to one shape.

// snakeKey is a JSON key as every answer spells them.
var snakeKey = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// neverSerialized are result types that stay between the service and the
// repository: rows, and the signals the repository answers the service with.
// They carry text, or are never handed to a transport, so they are given no
// JSON shape on purpose; a transport that needs one of them gets a view
// built for it (ConceptView, service.Hit, TaskView, LeaseView). A new entry
// needs a reason of the same kind; an entry that leaves needs its tags.
var neverSerialized = map[string]string{
	"store.Concept":        "a concept row: the service builds ConceptView from it",
	"store.PendingChunk":   "a chunk the indexer embeds: its text goes to the provider, not to a caller",
	"store.ConceptContent": "the files of a bundle, for the exporter and the edge rebuild",
	"store.Hit":            "a search hit before the service scores it; service.Hit is the answer",
	"store.TaskLease":      "a lease row; LeaseView and ClaimedTask are what a caller sees",
	"store.ClaimedTaskRow": "the queue's lease and path, for the service to finish the claim",
	"store.StaleTask":      "what the janitor writes back",
	"store.TypedConcept":   "a row of the task and skill listings; TaskView and SkillSummary are the answers",
	"store.DependencyEdge": "a depends_on edge with its status; ListTasks folds it into TaskView",
}

// pkgSource is a package as this test reads it: its structs by type name,
// and the types named in the results of its exported functions and methods.
type pkgSource struct {
	structs map[string]*ast.StructType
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
			if d.Name.IsExported() && d.Type.Results != nil {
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

// resultTypes walks from the results of the exported functions to every
// struct of the given packages they reach, embedded fields included.
func resultTypes(pkgs map[string]*pkgSource) []string {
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
				push(f.Type, pkg) // what encoding/json writes out: exported and embedded fields
			}
		}
	}
	for self, src := range pkgs {
		for _, r := range src.results {
			push(r, self)
		}
	}
	return out
}

// shapeProblems lists the fields of the result types that break the rule: an
// exported field without a snake_case `json` key, and a []byte that would go
// out as base64 (a JSON column is json.RawMessage). `-` opts a field out, and
// neverSerialized opts a whole type out.
func shapeProblems(pkgs map[string]*pkgSource, never map[string]string) []string {
	var bad []string
	for _, q := range resultTypes(pkgs) {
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

func TestResultTypesHaveASnakeCaseJSONShape(t *testing.T) {
	pkgs := map[string]*pkgSource{"service": readPackage(t, "."), "store": readPackage(t, "../store")}
	require.NotNil(t, pkgs["store"].structs["ConceptSummary"], "the repository's source was read")
	require.NotNil(t, pkgs["service"].structs["ConceptView"], "the service's source was read")

	reached := resultTypes(pkgs)
	for _, want := range []string{"store.ConceptSummary", "store.Neighbor", "store.AuditEntry", "store.Bundle", "service.ConceptView", "service.ClaimedTask"} {
		require.Contains(t, reached, want, "a type a transport serializes must be among the results")
	}
	require.Empty(t, shapeProblems(pkgs, neverSerialized), "result types without a snake_case JSON shape")
}

// The rule itself, on a package written for it.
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
	func New(p Param) (*Row, []*Embedded, map[string]Row, error) {
		var row *Row
		var rows []*Embedded
		return row, rows, map[string]Row{}, errNone
	}
	`), 0)
	require.NoError(t, err)
	src.add(f)
	pkgs := map[string]*pkgSource{"shape": src}

	assertShape := require.New(t)
	assertShape.ElementsMatch([]string{"shape.Row", "shape.Embedded"}, resultTypes(pkgs),
		"every result, and the structs embedded in them; a parameter and an unreached type are not results")
	assertShape.Equal([]string{
		"shape.Row.Raw: []byte goes out as base64; a JSON column is json.RawMessage",
		"shape.Row.Camel: json tag \"camelCase\", want a snake_case key",
		"shape.Row.Tagless: json tag \"\", want a snake_case key",
		"shape.Embedded.Public: json tag \"\", want a snake_case key",
	}, shapeProblems(pkgs, map[string]string{}), "OK, Spare and Hidden pass; inner and the embedded field are not named")
	assertShape.Empty(shapeProblems(pkgs, map[string]string{"shape.Row": "opted out", "shape.Embedded": "opted out"}))
}
