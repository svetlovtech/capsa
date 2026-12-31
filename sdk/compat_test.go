package sdk_test

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/okf"
	"github.com/svetlovtech/capsa/sdk"
)

// This is the compatibility file (docs/plugins-contract.md §2.3–§2.4): the use a plugin makes of the
// contract, written as the contract asks, compiled unchanged. A change that turns it red is a breaking
// change: a method or a field removed or retyped, a required method added to Extension, an optional
// interface reshaped. The file GROWS with every additive change — a field or a method added is named
// here in the same pull request, which TestTheCompatibilityFileNamesTheContract holds — and never
// shrinks: a deprecated name keeps its line until the release after the one that kept it.

// clockPlugin is a plugin written as the contract asks: Extension, and nothing else required.
type clockPlugin struct {
	host sdk.Host // given at construction by the composition root
}

var _ sdk.Extension = &clockPlugin{}
var _ sdk.Hosted = &clockPlugin{}

// Rules: a plugin with no type answers nil.
func (*clockPlugin) Rules() []sdk.TypeRule { return nil }

// UseHost is how a plugin built before the service takes the Host the composition root hands it.
func (p *clockPlugin) UseHost(h sdk.Host) { p.host = h }

// use names every method of Host and every field of every type that crosses, as a plugin does.
func (p *clockPlugin) use(ctx context.Context, id, slug, path, action string) (sdk.WriteResult, error) {
	c := sdk.Caller{ID: id, Name: "clock", Scopes: []string{"read", "write"}, BundleIDs: nil}
	f := p.host.FilterFor(c)
	f.Type, f.Tags, f.TagsAll, f.IncludeNotCurrent, f.Statuses = "Task", []string{"week"}, false, false, []string{"open"}
	f.BundleID, f.EmbeddingModel, f.PathPrefix, f.Stale = "", "", "tasks/", sdk.StaleOnly
	f.PathExact, f.IncludeNotCurrentTypes = "tasks/one", false
	var at time.Time
	f.CreatedAfter, f.CreatedBefore, f.UpdatedAfter, f.UpdatedBefore = at, at, at, at
	f.ExcludePathPrefixes, f.Source, f.GeneratedAfter, f.GeneratedBefore = nil, "", at, at
	f.Where = map[string]string{"x-capsa-rank": "1"}
	_ = f.Stale.None()
	_ = f.Stale.Valid()
	_ = []sdk.StaleFilter{sdk.StaleAny, sdk.StaleOnly, sdk.StaleExclude, sdk.StaleNamedAny}

	b, err := p.host.BundleFor(ctx, c, slug)
	if err != nil {
		return sdk.WriteResult{}, err
	}
	_, _, _, _, _, _, _ = b.ID, b.Slug, b.Title, b.Description, b.OKFVersion, b.CreatedAt, b.UpdatedAt

	rule := sdk.TypeRule{Type: okf.TaskType, Statuses: []string{"open", "done"}, Current: false, Leased: true}
	_, _, _, _ = rule.Type, rule.Statuses, rule.Current, rule.Leased

	o := sdk.WriteOptions{ExpectedVersion: 3, MustNotExist: false, ExceptLeaseOf: c.ID, AnyLeaseRefuses: false, Handoff: "where it stopped",
		Audit: &sdk.AuditRow{Action: action, Extra: sdk.Detail{"section": "steps"}}}
	_, _, _, _, _, _ = o.ExpectedVersion, o.MustNotExist, o.ExceptLeaseOf, o.AnyLeaseRefuses, o.Handoff, o.Audit
	res, err := p.host.Put(ctx, c, b, okf.Concept{ID: path, Type: rule.Type, Content: "---\ntype: Task\n---\nbody\n"}, o)
	if err != nil {
		return res, err
	}
	_, _, _, _ = res.ID, res.Changed, res.Version, res.Created

	p.host.Audit(ctx, c, action, b.ID, path, sdk.Detail{"expected_version": o.ExpectedVersion})
	if e := p.host.Embed(); e != nil {
		vectors, err := e.Embed(ctx, []string{"a query"}, sdk.EmbedQuery)
		if err == nil {
			_, _, _ = vectors, e.Dim(), e.Name()
		}
		_, _ = e.Embed(ctx, nil, sdk.EmbedDocument)
	}
	p.host.Wake()
	if p.host.Fit(res) {
		_ = sdk.BudgetBytes
		_ = sdk.JSONBytes(res)
		_ = sdk.FitsBudget(res, sdk.BudgetBytes)
	}
	return res, nil
}

// stubHost is a Host written outside the core — a test double's shape, as a plugin's own test writes one.
type stubHost struct{}

func (stubHost) Put(context.Context, sdk.Caller, sdk.Bundle, okf.Concept, sdk.WriteOptions) (sdk.WriteResult, error) {
	return sdk.WriteResult{ID: 1, Changed: true, Version: 1, Created: true}, nil
}
func (stubHost) BundleFor(context.Context, sdk.Caller, string) (sdk.Bundle, error) {
	return sdk.Bundle{ID: "b", Slug: "notes"}, nil
}
func (stubHost) FilterFor(sdk.Caller) sdk.Filter                                       { return sdk.Filter{} }
func (stubHost) Audit(context.Context, sdk.Caller, string, string, string, sdk.Detail) {}
func (stubHost) Embed() sdk.Embedder                                                   { return nil }
func (stubHost) Wake()                                                                 {}
func (stubHost) Fit(any) bool                                                          { return true }

// TestThePluginCompiles is the file's own end: a plugin written as the contract asks is a plugin, and
// its use of the contract runs against a Host written outside the core.
func TestThePluginCompiles(t *testing.T) {
	p := &clockPlugin{host: stubHost{}}
	require.Nil(t, p.Rules())
	res, err := p.use(t.Context(), "tok", "notes", "tasks/one", "task.create")
	require.NoError(t, err)
	require.True(t, res.Created)
}

// TestTheCompatibilityFileNamesTheContract holds that the file grows with the contract: every method of
// Extension, Host and Embedder, and every exported field of every type that crosses, is named in this
// file. A name added to the sdk without its line here is red.
func TestTheCompatibilityFileNamesTheContract(t *testing.T) {
	named := namesInFile(t, "compat_test.go")
	for _, typ := range []reflect.Type{
		reflect.TypeFor[sdk.Extension](), reflect.TypeFor[sdk.Host](), reflect.TypeFor[sdk.Hosted](), reflect.TypeFor[sdk.Embedder](),
		reflect.TypeFor[sdk.TypeRule](), reflect.TypeFor[sdk.Caller](), reflect.TypeFor[sdk.Bundle](),
		reflect.TypeFor[sdk.Filter](), reflect.TypeFor[sdk.WriteOptions](), reflect.TypeFor[sdk.WriteResult](),
		reflect.TypeFor[sdk.AuditRow](),
	} {
		if typ.Kind() == reflect.Interface {
			for m := range typ.Methods() {
				require.Contains(t, named, m.Name, "%s.%s is named in the compatibility file", typ, m.Name)
			}
			continue
		}
		for f := range typ.Fields() {
			require.Contains(t, named, f.Name, "%s.%s is named in the compatibility file", typ, f.Name)
		}
	}
}

// namesInFile is every identifier the file names: a key of a composite literal, a selector's name, a
// plain identifier.
func namesInFile(t *testing.T, file string) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, file, nil, 0)
	require.NoError(t, err)
	out := map[string]bool{}
	ast.Inspect(parsed, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.Ident:
			out[v.Name] = true
		case *ast.SelectorExpr:
			out[v.Sel.Name] = true
		}
		return true
	})
	return out
}
