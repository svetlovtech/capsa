package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// writeBatch is one native write request: one transaction — everything in it
// commits or nothing does. Its entries run in order, and each is bound only
// when the lane before it allows it (doc.go, rule 3). It is built with the
// SDK and sent by Repo.Send, which answers what each variable ended with.
//
// A family composes its lanes with a few calls. Every value is a parameter,
// declared once by its name and referenced through the ParamRef its method
// returns; a variable is bound once by its name. The names with an underscore
// are the core's own (the audit's, the children's): a family's lanes take
// plain names.
//
// A token's revocation — a lookup, a lane, a set, the audit row last:
//
//	w := newWrite("revoke_token")
//	id := w.Str("id", tokID)
//	actor := w.Str("actor", a.Actor)
//	w.Lookup("_t", helixdb.LabelToken, "id", id)                            // a node stream: the answer is its ids
//	w.When("u", "_t", Of("_t", helix.PredIsNull("revoked_at")))            // the lane: the token, while active
//	w.Set("s", "u", "u", helix.Props{helix.Prop("revoked_at", helix.ExprTimestamp())})
//	w.CounterIf("u", helixdb.AuditCounter)
//	w.AuditIf("u", a, nil, id, nil)                                        // the row, last, under the lane
//	ans, err := r.Send(ctx, w)
//	// ans.Has("_t"): the token is there; ans.Has("u"): it was revoked here.
//
// A concept's chunks and links, replaced inside its write:
//
//	w.Lookup("cn", helixdb.LabelConcept, "key", key)
//	w.When("u", "cn", Of("cn", laneGuard(opts, helix.PredEq("version", expected))...))
//	w.DropChildren("old", "u", "u", helixdb.EdgeHasChunk)                  // the old chunk nodes, with their relationships
//	w.Children("chunks", "u", helixdb.LabelChunk, helixdb.EdgeHasChunk, chunkProps)
//	w.DropEdges("links", "u", "u", helixdb.EdgeLinks)                      // the edges alone: the neighbours stay
//	w.Each("links", func(b *writeBody) {                                   // one edge per row, its target looked up
//		b.Bind("t", helix.G().NWithLabelWhere(helixdb.LabelConcept, helix.SourceEq("key", linkKey)))
//		b.When("e", "t", helix.G().N(helix.NodeVar("u")).AddE(helixdb.EdgeLinks, helix.NodeVar("t"), helix.Props{helix.Prop("kind", kind)}))
//	})
type writeBatch struct {
	q      *helix.WriteQueryBuilder
	rets   []string
	names  map[string]bool
	err    error         // the first building mistake: the caller's, and nothing is sent
	audits []counterLane // the counters of its rows, in order
}

func newWrite(name string) *writeBatch {
	return &writeBatch{q: helix.WriteQuery(name), names: map[string]bool{}}
}

// The parameters. Each declares one by name — twice is a mistake the SDK
// names — and returns the reference a property or a predicate takes.

// Str declares a string parameter.
func (w *writeBatch) Str(name, value string) helix.ParamRef {
	return w.q.ParamString(name, value)
}

// I64 declares an integer parameter: a version, an id, an instant in epoch
// milliseconds (Time does that one).
func (w *writeBatch) I64(name string, value int64) helix.ParamRef {
	return w.q.ParamI64(name, value)
}

// Bool declares a boolean parameter.
func (w *writeBatch) Bool(name string, value bool) helix.ParamRef {
	return w.q.ParamBool(name, value)
}

// F64 declares a floating-point parameter.
func (w *writeBatch) F64(name string, value float64) helix.ParamRef {
	return w.q.ParamF64(name, value)
}

// Time declares an instant as the graph keeps it: an i64 of epoch
// milliseconds. For an instant of the client's choosing — a date from a
// file; never for one the server must judge (doc.go, rule 6).
func (w *writeBatch) Time(name string, t time.Time) helix.ParamRef {
	return w.q.ParamI64(name, Millis(t))
}

// Strs declares a string-array parameter; nil is an empty array.
func (w *writeBatch) Strs(name string, values []string) helix.ParamRef {
	return w.q.ParamArray(name, orEmpty(values), helix.ParamTypeString())
}

// I64s declares an i64-array parameter: a list of ids; nil is an empty array.
func (w *writeBatch) I64s(name string, values []int64) helix.ParamRef {
	return w.q.ParamArray(name, orEmpty(values), helix.ParamTypeI64())
}

// Rows declares the array a for_each walks: one object per row, every field
// declared and typed in fields (helix.ParamTypeObjectFields) and present in
// every row. nil is an empty array: the body never runs. An optional
// property is two arrays and two for_each, never a nullable field (doc.go,
// rule 7).
func (w *writeBatch) Rows(name string, rows []map[string]any, fields helix.QueryParamType) helix.ParamRef {
	return w.q.ParamArray(name, orEmpty(rows), fields)
}

// The entries. Each binds a variable to a traversal; the answer carries that
// variable's rows.

// Bind adds an entry that always runs.
func (w *writeBatch) Bind(name string, t *helix.Traversal) *writeBatch {
	return w.add(name, helix.BatchCondition{}, false, t)
}

// If adds an entry that runs only when the condition holds: one of the
// SDK's VarNotEmpty, VarEmpty, VarMinSize on a variable bound before.
func (w *writeBatch) If(name string, cond helix.BatchCondition, t *helix.Traversal) *writeBatch {
	return w.add(name, cond, true, t)
}

// When adds an entry that runs only if on ended with a row: the lane. A
// refused lane (nothing matched) ends empty too, and everything under it is
// skipped — that is how a write refuses itself and writes no audit row.
func (w *writeBatch) When(name, on string, t *helix.Traversal) *writeBatch {
	return w.If(name, helix.VarNotEmpty(on), t)
}

// Unless adds an entry that runs only if on is empty: the create lane, on a
// lookup that found nothing.
func (w *writeBatch) Unless(name, on string, t *helix.Traversal) *writeBatch {
	return w.If(name, helix.VarEmpty(on), t)
}

func (w *writeBatch) add(name string, cond helix.BatchCondition, gated bool, t *helix.Traversal) *writeBatch {
	if w.names[name] {
		w.fail(fmt.Errorf("the variable %s is bound twice", name))
		return w
	}
	if t == nil {
		w.fail(fmt.Errorf("the variable %s: no traversal", name))
		return w
	}
	w.names[name] = true
	if gated {
		w.q.VarAsIf(name, cond, t)
	} else {
		w.q.VarAs(name, t)
	}
	w.rets = append(w.rets, name)
	return w
}

// Lookup binds name to the nodes of the label whose property equals value:
// by an indexed property (a key, a hash, an id), or `$id` as an integer. The
// variable is a node stream — later entries read it as nodes, and its answer
// is the ids. To read properties in the request, add a Project of it: a
// value_map turns a variable into a scalar stream, and that one is no longer
// a node (the server refuses it: "is not a node stream").
func (w *writeBatch) Lookup(name, label, prop string, value any) *writeBatch {
	return w.Bind(name, helix.G().NWithLabelWhere(label, helix.SourceEq(prop, value)))
}

// Create is the create lane: a new node of the label, with the properties,
// bound to name — only when on is empty. A create over a value that is
// unique is refused by the server (a UniqueViolationError) unless a lane
// guards it: this one does, and a race between two creators is decided by
// the unique index.
func (w *writeBatch) Create(name, on, label string, props helix.Props) *writeBatch {
	return w.Unless(name, on, helix.G().AddN(label, props))
}

// Set sets and removes properties on the nodes of from, under the lane on.
// An absent value is a removed property, never a null: `removes` names the
// ones to take away.
func (w *writeBatch) Set(name, on, from string, sets helix.Props, removes ...string) *writeBatch {
	t := helix.G().N(helix.NodeVar(from))
	for _, prop := range sets {
		t = t.SetProperty(prop.Name, prop.Value)
	}
	for _, prop := range removes {
		t = t.RemoveProperty(prop)
	}
	return w.When(name, on, t)
}

// Project reads properties of the nodes of from inside the request: a
// variable of the asked properties, for the answer (a projection of an
// empty stream is empty). The read sees what the entries before it wrote.
func (w *writeBatch) Project(name, from string, props ...string) *writeBatch {
	return w.Bind(name, helix.G().N(helix.NodeVar(from)).ValueMap(props...))
}

// DropNodes removes the nodes of from, with their relationships (doc.go,
// rule 8). The entry answers nothing, whatever it dropped: what must be
// known of them is read before, with a Project.
func (w *writeBatch) DropNodes(name, on, from string) *writeBatch {
	return w.When(name, on, helix.G().N(helix.NodeVar(from)).Drop())
}

// DropChildren removes the nodes the edge leads to from each of from, with
// their own relationships: how a concept's chunks, versions or files are
// replaced, by what exists at that moment.
func (w *writeBatch) DropChildren(name, on, from, edge string) *writeBatch {
	return w.When(name, on, helix.G().N(helix.NodeVar(from)).Out(edge).Drop())
}

// DropEdges removes the edges of the type that leave from, and nothing else:
// the nodes they led to stay. The other form is the trap (doc.go, rule 8).
func (w *writeBatch) DropEdges(name, on, from, edge string) *writeBatch {
	return w.When(name, on, helix.G().N(helix.NodeVar(from)).OutE(edge).Drop())
}

// Edge adds an edge of the type from each of from to the node of to, with
// the edge's properties (nil for none), under the lane on.
func (w *writeBatch) Edge(name, on, from, edge, to string, props helix.Props) *writeBatch {
	return w.When(name, on, helix.G().N(helix.NodeVar(from)).AddE(edge, helix.NodeVar(to), props))
}

// Children writes one node of the label per row of the array parameter,
// each behind an edge of the type from the lane's node (from). The edge is
// created inside the for_each body (doc.go, rule 7); an empty array writes
// nothing and the entries after it still run; a lane that is empty writes
// nothing either.
func (w *writeBatch) Children(param, from, label, edge string, props helix.Props) *writeBatch {
	return w.Each(param, func(b *writeBody) {
		b.Bind("_child", helix.G().N(helix.NodeVar(from)).AddN(label, props))
		b.Bind("_edge", helix.G().N(helix.NodeVar(from)).AddE(edge, helix.NodeVar("_child"), nil))
	})
}

// Each runs the body once per row of the array parameter (declared with
// Rows). A variable bound in the body is that row's alone: it is not in the
// answer, and a variable of the request is read there as it is outside.
func (w *writeBatch) Each(param string, body func(b *writeBody)) *writeBatch {
	b := &writeBody{b: &helix.WriteBatch{}, names: map[string]bool{}}
	body(b)
	if b.err != nil && w.err == nil {
		w.err = b.err
	}
	w.q.ForEachParam(param, b.b)
	return w
}

// counterLane is one counter as a request used it: its variables — "_ctr",
// "_bump"…, with a number after the first row's — and the lane its audit
// row is under.
type counterLane struct {
	lane string // the caller's lane, "" for a write that is never refused
	n    int    // the row's rank in the request: its variables' suffix
	row  bool   // its audit row was written
}

// freshCounter makes the counter at 1 — as an f64 from its first value,
// because the server's add makes one and every seq is written one way.
func (c *counterLane) freshCounter(name helix.ParamRef) *helix.Traversal {
	return helix.G().AddN(helixdb.LabelCounter, helix.Props{
		helix.Prop("name", name), helix.Prop("value", helix.F64(1)),
	})
}

func (c *counterLane) suffix() string {
	if c.n == 0 {
		return ""
	}
	return strconv.Itoa(c.n + 1)
}

func (c *counterLane) ctr() string      { return "_ctr" + c.suffix() }
func (c *counterLane) laneGate() string { return "_lane" + c.suffix() }
func (c *counterLane) bump() string     { return "_bump" + c.suffix() }
func (c *counterLane) none() string     { return "_none" + c.suffix() }
func (c *counterLane) fresh() string    { return "_mk" + c.suffix() }
func (c *counterLane) rowVar() string   { return "_row" + c.suffix() }
func (c *counterLane) firstVar() string { return "_first" + c.suffix() }

// CounterIf grows the counter `name` — only when the lane wrote — inside
// this request: the order of what is written (doc.go, rule 4). The first
// write that needs the counter makes it, at 1; nothing is written when the
// lane is refused, not even the counter. The counter it used is remembered
// for the AuditIf that follows it.
//
// lane is a variable of this request; "" stands for a write that is never
// refused — an audit row on its own.
//
// A request can record more than one row — a skill's files, then the skill
// itself: one CounterIf and one AuditIf per row, each pair under its lane,
// the rows in the order the feed must show them.
func (w *writeBatch) CounterIf(lane, name string) *writeBatch {
	c := &counterLane{lane: lane, n: len(w.audits)}
	param := w.Str("_counter"+c.suffix(), name)
	w.Bind(c.ctr(), helix.G().NWithLabelWhere(helixdb.LabelCounter, helix.SourceEq("name", param)))
	// The lane wrote and the counter is there: one node, the bump's gate.
	gate := c.ctr()
	if lane != "" {
		gate = c.laneGate()
		w.When(c.laneGate(), lane, helix.G().N(helix.NodeVar(c.ctr())).Limit(1))
	}
	w.When(c.bump(), gate, helix.G().N(helix.NodeVar(c.ctr())).
		SetProperty("value", helix.ExprProp("value").Add(helix.ExprVal(int64(1)))))
	if lane != "" {
		// The lane wrote and there is no counter: the first row makes it.
		w.Unless(c.none(), c.ctr(), helix.G().N(helix.NodeVar(lane)).Limit(1))
		w.When(c.fresh(), c.none(), c.freshCounter(param))
	} else {
		w.Unless(c.fresh(), c.ctr(), c.freshCounter(param))
	}
	w.audits = append(w.audits, *c)
	return w
}

// AuditIf writes an audit row from the counter the last CounterIf grew —
// among the last entries of the request, under the same lane: a refused
// write writes no row. The row names the bundle by b (nil for none: a
// token's row) and the path; detail is what the row's `detail` holds besides
// — identifiers only — and a boolean `changed` in it becomes the row's own
// property, which the change feed hides when it is false. An Extra that does
// not marshal refuses the request before anything is sent.
func (w *writeBatch) AuditIf(lane string, a AuditRow, b *Bundle, path string, detail map[string]any) *writeBatch {
	if len(w.audits) == 0 || w.audits[len(w.audits)-1].lane != lane || w.audits[len(w.audits)-1].row {
		w.fail(fmt.Errorf("an audit row follows its own CounterIf, under the same lane (%q)", lane))
		return w
	}
	c := &w.audits[len(w.audits)-1]
	raw, err := json.Marshal(detail) //nolint:errchkjson // identifiers, counts and time values
	if err != nil {
		w.fail(fmt.Errorf("the audit detail: %w", err))
		return w
	}
	if detail == nil {
		raw = []byte(`{}`)
	}
	s := c.suffix()
	props := helix.Props{
		helix.Prop("at", helix.ExprTimestamp()),
		helix.Prop("actor", w.Str("_a_actor"+s, a.Actor)),
		helix.Prop("action", w.Str("_a_action"+s, a.Action)),
		helix.Prop("detail", w.Str("_a_detail"+s, string(raw))),
	}
	if a.TokenID != "" {
		props = append(props, helix.Prop("token_id", w.Str("_a_token"+s, a.TokenID)))
	}
	if b != nil {
		props = append(props,
			helix.Prop("bundle", w.Str("_a_bundle"+s, b.Slug)),
			helix.Prop("bundle_id", w.Str("_a_bundle_id"+s, b.ID)))
	}
	if path != "" {
		props = append(props, helix.Prop("path", w.Str("_a_path"+s, path)))
	}
	if changed, ok := detail["changed"].(bool); ok {
		props = append(props, helix.Prop("changed", helix.ExprVal(changed)))
	}
	// The row's seq is the counter's value as this request left it: read on
	// the counter's own node, after the bump — or on the one just made.
	row := append(slices.Clone(props), helix.Prop("seq", helix.ExprInput(helix.ExprProp("value"))))
	w.When(c.rowVar(), c.bump(), helix.G().N(helix.NodeVar(c.ctr())).AddN(helixdb.LabelAudit, row))
	w.When(c.firstVar(), c.fresh(), helix.G().N(helix.NodeVar(c.fresh())).AddN(helixdb.LabelAudit, row))
	c.row = true
	return w
}

// request is the built request: every variable bound, in the answer.
func (w *writeBatch) request() (helix.Request, error) {
	if w.err != nil {
		return nil, w.err
	}
	if err := w.q.Validate(); err != nil {
		return nil, fmt.Errorf("the request: %w", err)
	}
	return w.q.Returning(w.rets...), nil
}

func (w *writeBatch) fail(err error) {
	if w.err == nil {
		w.err = err
	}
}

// writeBody is the body of a for_each: its entries run once per row, and a
// variable bound here is that row's alone.
type writeBody struct {
	b     *helix.WriteBatch
	names map[string]bool
	err   error
}

// Bind adds an entry that runs for every row.
func (b *writeBody) Bind(name string, t *helix.Traversal) *writeBody {
	return b.add(name, helix.BatchCondition{}, false, t)
}

// When adds an entry that runs for a row only if on ended with a node for
// it — a lookup that found its target.
func (b *writeBody) When(name, on string, t *helix.Traversal) *writeBody {
	return b.add(name, helix.VarNotEmpty(on), true, t)
}

// Unless adds an entry that runs for a row only if on is empty.
func (b *writeBody) Unless(name, on string, t *helix.Traversal) *writeBody {
	return b.add(name, helix.VarEmpty(on), true, t)
}

func (b *writeBody) add(name string, cond helix.BatchCondition, gated bool, t *helix.Traversal) *writeBody {
	if b.names[name] {
		if b.err == nil {
			b.err = fmt.Errorf("the variable %s is bound twice in the body", name)
		}
		return b
	}
	if t == nil {
		if b.err == nil {
			b.err = fmt.Errorf("the variable %s: no traversal", name)
		}
		return b
	}
	b.names[name] = true
	if gated {
		b.b.VarAsIf(name, cond, t)
	} else {
		b.b.VarAs(name, t)
	}
	return b
}

// Of is the nodes bound to name that pass the predicates: a lane's guard is
// written on it — the version the read saw, a lease rule (laneGuard).
func Of(name string, preds ...helix.Predicate) *helix.Traversal {
	switch len(preds) {
	case 0:
		return helix.G().N(helix.NodeVar(name))
	case 1:
		return helix.G().N(helix.NodeVar(name)).Where(preds[0])
	default:
		return helix.G().N(helix.NodeVar(name)).Where(helix.PredAnd(preds...))
	}
}

// ByID is the nodes whose `$id` is in the i64 array parameter (declared
// with I64s), that pass the predicates: a lookup by the nodes' own ids. An
// unknown id is no row, an empty list none.
func ByID(ids helix.ParamRef, preds ...helix.Predicate) *helix.Traversal {
	t := helix.G().N(helix.NodeParam(ids.Name))
	switch len(preds) {
	case 0:
	case 1:
		t = t.Where(preds[0])
	default:
		t = t.Where(helix.PredAnd(preds...))
	}
	return t
}

// All is every node of the label that passes the source predicates: a
// label-wide read or a drop, with no range to walk.
func All(label string, preds ...helix.SourcePredicate) *helix.Traversal {
	switch len(preds) {
	case 0:
		return helix.G().NWithLabel(label)
	case 1:
		return helix.G().NWithLabelWhere(label, preds[0])
	default:
		return helix.G().NWithLabelWhere(label, helix.SourceAnd(preds...))
	}
}

// H1f: a concept read back by its node id — a page on `$id` walks the label
// (the node's own id is no indexed property). OneByID reads the one node of
// an id through the id parameter, the lookup of docs/helixdb.md §3: found is
// false when the id is not there, and props is what the row carries — `$id`
// when none is named. A read: no lane, no audit.
func (r *Repo) OneByID(ctx context.Context, id int64, props ...string) (*Row, bool, error) {
	q := helix.ReadQuery("node_by_id")
	ids := q.ParamArray("ids", []int64{id}, helix.ParamTypeI64())
	if len(props) == 0 {
		props = []string{"$id"}
	}
	q.VarAs("row", ByID(ids).ValueMap(props...))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("row"), &out); err != nil {
		return nil, false, err
	}
	rows, err := Rows(out["row"])
	if err != nil {
		return nil, false, fmt.Errorf("the node by id: %w", err)
	}
	if len(rows) == 0 {
		return nil, false, nil
	}
	return &rows[0], true, nil
}
