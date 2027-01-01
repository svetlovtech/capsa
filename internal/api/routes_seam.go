package api

import (
	"net/http"
	"reflect"
)

// Route is one line of the routes' table as a plugin brings it: the seam's row (v1.go), by
// alias. A plugin builds its lines with OnBoth and OnConsole, the exported twins of the table's
// own builders, and the document's Doc in place of opDoc; .ofLint() stays the package's own —
// the door sets a plugin's rows under the plugin's group (extensionRoutes, v1.go).
type Route = route

// Routes is what a plugin gives of routes: the lines of its group, built for the door that
// mounts them, and mounted by Register under the plugin's state. A row names a handler and
// captures nothing, so the door itself is handed: the rows are the door's handlers' method
// values. The lines are joined under the plugin's group at its place in the table, answer 404
// naming the plugin while it is off, and return over what stood when it is on again
// (docs/plugins-contract.md §1.3).
type Routes interface{ Routes(door *Handler) []Route }

// The exported twins stand beside the builders they twin, named apart from them: a name that differs from
// another by its case alone is refused by the linter, and a directive is never the answer.

// OnBoth is a line a plugin mounts on both APIs: /api/admin behind the admin scope, /api/v1
// behind scope, with the document's d (never nil).
func OnBoth(method, pattern, scope string, h http.HandlerFunc, d *Doc) Route {
	return both(method, pattern, scope, h, docOf(d))
}

// OnConsole is a line of the console alone a plugin mounts: under /api/admin behind scope, and on /api/v1
// never, nor in its document — under /api/admin the document describes it, as it describes a line of both.
func OnConsole(method, pattern, scope string, h http.HandlerFunc, d *Doc) Route {
	return consoleOnly(method, pattern, scope, h).documented(docOf(d))
}

// Doc is what the document says of a plugin's operation: the fields of opDoc a line of the
// table carries — its summary, the resource it is of (the document's tag), the query
// parameters the handler reads, the Go types of its body and of its answer (nil for a body it
// has none), the answer's code (200 unless the operation creates, then 201) and what it
// answers 400 for beside the common causes. A header, an archive, bytes and a multipart body
// are the core's lines' alone. The body and the answer are types the handler decodes and
// writes — named in the package of the handler, exported where the plugin's file names them.
type Doc struct {
	Summary string
	Kind    string
	Query   []Query
	Body    reflect.Type
	Answer  reflect.Type
	Status  int
	Refuses string
}

// Query is one query parameter a plugin's handler reads. Required says the
// handler refuses a request without the parameter.
type Query struct {
	Name, Type, Description string
	Required                bool
}

// docOf copies a plugin's Doc into the document's opDoc: one place, so the two cannot drift.
func docOf(d *Doc) *opDoc {
	if d == nil {
		return nil
	}
	doc := &opDoc{summary: d.Summary, kind: d.Kind, body: d.Body, answer: d.Answer, status: d.Status, refuses: d.Refuses}
	for _, q := range d.Query {
		doc.query = append(doc.query, queryDoc{name: q.Name, typ: q.Type, description: q.Description, required: q.Required})
	}
	return doc
}
