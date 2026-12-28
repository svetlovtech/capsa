package postgres

// The boundary of errors.go, held over the package's own sources: no statement of the package wraps an error
// that did not pass mapErr — the server's message never travels with an error, for a message can quote a
// literal of the statement. This test needs no server and reads no file outside the package's directory.

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/store"
)

// statementNames are the method names by which this package reaches the database: a call of one of them in
// the expression that produced a wrapped error is a statement's error.
var statementNames = map[string]bool{
	"QueryRowContext": true, "QueryRow": true, "QueryContext": true, "Query": true,
	"ExecContext": true, "Exec": true, "PrepareContext": true, "Prepare": true,
	"BeginTx": true, "Scan": true, "Err": true,
}

// wrapVerbs walks a format string: every verb, so the arguments a %w wraps are found by their place.
var wrapVerbs = regexp.MustCompile(`%[-+# 0-9.]*([a-zA-Z])`)

// wrappedArgs answers the argument positions a %w verb takes, in the order the verbs ask for them.
func wrappedArgs(fmtExpr ast.Expr, args []ast.Expr) []int {
	lit, ok := fmtExpr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING || len(args) == 0 {
		return nil // a computed format: the rule holds at the call's own review, not here
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return nil
	}
	s = strings.ReplaceAll(s, "%%", "")
	out, n := []int{}, 0
	for _, m := range wrapVerbs.FindAllStringSubmatch(s, -1) {
		if m[1] == "w" && n < len(args) {
			out = append(out, n)
		}
		if m[1] != "%" {
			n++
		}
	}
	return out
}

// funcLitCarries says whether a function literal passed as an argument carries a statement's error out raw:
// its body reaches a statement and never calls mapErr — an error that leaves it unmapped. A literal that
// maps its own statements (as the write callbacks do) carries nothing raw out of it.
func funcLitCarries(fl *ast.FuncLit) (stmt, mapped bool) {
	ast.Inspect(fl.Body, func(n ast.Node) bool {
		if ce, ok := n.(*ast.CallExpr); ok {
			switch fn := ce.Fun.(type) {
			case *ast.SelectorExpr:
				if statementNames[fn.Sel.Name] {
					stmt = true
				}
			case *ast.Ident:
				if fn.Name == "mapErr" {
					mapped = true
				}
			}
		}
		return true
	})
	return stmt, mapped
}

// boundaryWalker reads one function at a time: an identifier to the expression that produced it, so a bare
// wrap is traced to its statement. A literal body's statements are the literal's own wraps to hold, and the
// rule holds them at their own sites.
type boundaryWalker struct {
	fset *token.FileSet
	path string
	env  map[string]ast.Expr
	maps map[string]bool
	raw  map[string]bool
	bad  []string
}

// track remembers an assignment: an identifier to the expression that produced it.
func (w *boundaryWalker) track(v *ast.AssignStmt) {
	if len(v.Rhs) == 1 {
		for _, lhs := range v.Lhs {
			if id, ok := lhs.(*ast.Ident); ok {
				w.env[id.Name] = v.Rhs[0]
			}
		}
		return
	}
	for i, lhs := range v.Lhs {
		if i < len(v.Rhs) {
			if id, ok := lhs.(*ast.Ident); ok {
				w.env[id.Name] = v.Rhs[i]
			}
		}
	}
}

// trace walks an expression: a statement reached, and mapErr met, however deep — through the identifiers
// the expression names, to the assignments that produced them. A call of another function of this package
// that passes its statement errors through mapErr inside itself stands: the rule holds those errors at that
// function's own wraps.
func (w *boundaryWalker) trace(e ast.Expr, seen map[string]bool) (stmt, mapped bool) {
	ast.Inspect(e, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.FuncLit:
			s, m := funcLitCarries(v)
			if s && !m {
				stmt = true // a literal that reaches a statement and never calls mapErr carries its error out raw
			}
			return false // judged above; its own wraps are the rule's at their own sites
		case *ast.CallExpr:
			switch fn := v.Fun.(type) {
			case *ast.SelectorExpr:
				if statementNames[fn.Sel.Name] || w.raw[fn.Sel.Name] {
					stmt = true
				} else if w.maps[fn.Sel.Name] {
					mapped = true
				}
			case *ast.Ident:
				if fn.Name == "mapErr" || w.maps[fn.Name] {
					mapped = true
				} else if w.raw[fn.Name] {
					stmt = true
				}
			}
		case *ast.Ident:
			if seen[v.Name] {
				return true
			}
			seen[v.Name] = true
			if prod, ok := w.env[v.Name]; ok {
				s, m := w.trace(prod, seen)
				stmt, mapped = stmt || s, mapped || m
			}
		}
		return true
	})
	return stmt, mapped
}

func (w *boundaryWalker) visit(ce *ast.CallExpr) {
	sel, ok := ce.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Errorf" {
		return
	}
	if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "fmt" || len(ce.Args) == 0 {
		return
	}
	for _, ai := range wrappedArgs(ce.Args[0], ce.Args[1:]) {
		id, ok := ce.Args[1+ai].(*ast.Ident)
		if !ok {
			continue // mapErr, a wrapper of the package, a sentinel: the shape the files write
		}
		prod, tracked := w.env[id.Name]
		if !tracked {
			continue // a parameter or a package sentinel: the caller's wrap is the site the rule holds
		}
		if call, ok := prod.(*ast.CallExpr); ok {
			if fsel, ok := call.Fun.(*ast.SelectorExpr); ok && fsel.Sel.Name == "Scan" {
				continue // the raw-scan layer: the error comes as it came, the caller's to read sql.ErrNoRows from
			}
		}
		stmt, mapped := w.trace(prod, map[string]bool{id.Name: true})
		if mapped || !stmt {
			continue
		}
		pos := w.fset.Position(ce.Pos())
		w.bad = append(w.bad, pos.Filename+":"+strconv.Itoa(pos.Line)+": fmt.Errorf wraps "+id.Name+
			": a statement's error that did not pass mapErr")
	}
}

func TestStatementsWrapThroughMapErr(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read the package: %v", err)
	}
	names := []string{}
	for _, en := range entries {
		name := en.Name()
		if en.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		names = append(names, name)
	}
	// First pass: the functions of the package judged at their own grain — whether they pass their statement
	// errors through mapErr inside themselves (a call of one stands), or return a statement's error as it
	// came (the scan layer's transparency: a call of one carries a statement's error, and the rule holds the
	// wrap where the caller wraps it).
	mappers := map[string]bool{}
	raw := map[string]bool{}
	for _, name := range names {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			fd, ok := n.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				return true
			}
			w := &boundaryWalker{fset: fset, path: name, env: map[string]ast.Expr{}, maps: mappers}
			ast.Inspect(fd.Body, func(m ast.Node) bool {
				switch v := m.(type) {
				case *ast.AssignStmt:
					w.track(v)
				case *ast.ReturnStmt:
					if raw[fd.Name.Name] {
						return false
					}
					for _, res := range v.Results {
						if id, ok := res.(*ast.Ident); ok {
							if stmt, mapped := w.trace(id, map[string]bool{id.Name: true}); stmt && !mapped {
								raw[fd.Name.Name] = true
							}
						}
					}
					return false
				}
				return true
			})
			if !raw[fd.Name.Name] {
				ast.Inspect(fd.Body, func(m ast.Node) bool {
					if ce, ok := m.(*ast.CallExpr); ok {
						if id, ok := ce.Fun.(*ast.Ident); ok && id.Name == "mapErr" {
							mappers[fd.Name.Name] = true
						}
					}
					return !mappers[fd.Name.Name]
				})
			}
			return false
		})
	}
	for _, name := range names {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		w := &boundaryWalker{fset: fset, path: name, env: map[string]ast.Expr{}, maps: mappers, raw: raw}
		inFunc := false
		var walk func(ast.Node) bool
		walk = func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.FuncDecl:
				inFunc = true
				w.env = map[string]ast.Expr{} // one function at a time: its own assignments
			case *ast.FuncLit:
				saved := w.env // a closure reads the function's assignments, its own stay inside it
				w.env = map[string]ast.Expr{}
				maps.Copy(w.env, saved)
				ast.Inspect(v.Body, walk)
				w.env = saved
				return false // walked above
			case *ast.AssignStmt:
				if !inFunc {
					return true
				}
				w.track(v)
			case *ast.CallExpr:
				if inFunc {
					w.visit(v)
				}
			}
			return true
		}
		ast.Inspect(f, walk)
		for _, bad := range w.bad {
			t.Errorf("%s", bad)
		}
	}
}

// mapErr answers an error the package made already as it is: a statement's error may pass the boundary twice —
// a scan helper maps it inside, and the caller wraps what the helper answered — and a second pass must not lower
// the state the first pass found to unknown. A driver's error built by hand, mapped twice, keeps its SQLState and
// its constraint; a unique violation keeps its type and its index.
func TestMapErrAnswersOwnErrorAsItIs(t *testing.T) {
	first := mapErr(&pgconn.PgError{Code: "42704"})
	fe, ok := errors.AsType[*Error](first)
	require.True(t, ok)
	require.Equal(t, "42704", fe.SQLState)

	second := mapErr(first)
	se, ok := errors.AsType[*Error](second)
	require.True(t, ok)
	require.Equal(t, fe.SQLState, se.SQLState)
	require.Equal(t, fe.Constraint, se.Constraint)

	violation := mapErr(&pgconn.PgError{Code: uniqueViolation, ConstraintName: "concepts_path_key"})
	_, ok = errors.AsType[*store.UniqueViolationError](violation)
	require.True(t, ok)

	again := mapErr(violation)
	kept, ok := errors.AsType[*store.UniqueViolationError](again)
	require.True(t, ok)
	require.Equal(t, "concepts_path_key", kept.Index)
}
