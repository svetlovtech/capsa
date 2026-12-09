package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
)

// Page is one native read (doc.go, rule 1): the nodes of one label that pass
// one range predicate on the sort property and the filters beside it, in
// index order, cut to a limit, with the asked properties. It is built with
// NewPage and sent by Repo.Rows, one Row an object.
//
//	page := NewPage(helixdb.LabelConcept).
//		After("key", slug+"/"+after).            // one bound: the cursor's
//		In("status", []string{"draft", "stable"}). // a filter with an equality index
//		Asc("key").Limit(limit + 1).              // the look-ahead row is the caller's
//		Props("$id", "path", "title")
//	rows, err := r.Rows(ctx, page)
//
// A newest-first page reads an ascending index backwards: one bound from the
// low end and Desc — NewPage(helixdb.LabelAudit).After("seq", 0).Desc("seq")
// — never a second bound for "everything below".
type Page struct {
	q      *helix.ReadQueryBuilder
	label  string
	preds  []helix.SourcePredicate
	bound  string // the property of the one bound, "" until After or Before
	order  string // the sort property, "" for the label's own order
	desc   bool
	limit  int // <= 0: every row
	props  []string
	params int   // the filters' parameters, numbered
	err    error // the first building mistake: the caller's, and nothing is sent
}

// NewPage starts a read of the label's nodes.
func NewPage(label string) *Page {
	return &Page{q: helix.ReadQuery("page"), label: label}
}

// After keeps the nodes whose sort property is greater than bound — the
// cursor's exclusive lower bound. A page takes one bound only (rule 1): a
// second call is refused when the request is built. The bound is typed by
// its value: a string, an integer, a time (as epoch milliseconds).
func (p *Page) After(prop string, bound any) *Page {
	return p.rangeOf(helix.SourceGt, prop, bound)
}

// Before keeps the nodes whose property is less than bound: the newest-first
// page's upper bound when the low end is not a bound of the property.
func (p *Page) Before(prop string, bound any) *Page {
	return p.rangeOf(helix.SourceLt, prop, bound)
}

func (p *Page) rangeOf(order func(string, any) helix.SourcePredicate, prop string, bound any) *Page {
	if p.bound != "" {
		p.fail(fmt.Errorf("a page takes one bound, and %s has one already", p.bound))
		return p
	}
	p.bound = prop
	p.preds = append(p.preds, order(prop, p.param("after", bound)))
	return p
}

// Asc orders the page by the property, ascending: the index's own order.
func (p *Page) Asc(prop string) *Page { return p.by(prop, false) }

// Desc orders the page by the property, descending.
func (p *Page) Desc(prop string) *Page { return p.by(prop, true) }

func (p *Page) by(prop string, desc bool) *Page {
	p.order, p.desc = prop, desc
	return p
}

// Eq filters the page on a property's equality (rule 2: the property has an
// equality index). The value is typed as After's bound is; a time is epoch
// milliseconds.
func (p *Page) Eq(prop string, value any) *Page {
	p.preds = append(p.preds, helix.SourceEq(prop, p.param(p.name("eq"), value)))
	return p
}

// In filters the page on a property's membership in values — a token's
// bundle restriction is `In("bundle_id", tok.BundleIDs)`. The list is a
// typed array parameter: nil or empty answers no rows, never an error (an
// empty literal list is refused by the server as invalid JSON).
func (p *Page) In(prop string, values []string) *Page {
	p.preds = append(p.preds, helix.SourceIsIn(prop, p.q.ParamArray(p.name("in"), orEmpty(values), helix.ParamTypeString())))
	return p
}

// InInts is In for integers — a list of ids.
func (p *Page) InInts(prop string, values []int64) *Page {
	p.preds = append(p.preds, helix.SourceIsIn(prop, p.q.ParamArray(p.name("in"), orEmpty(values), helix.ParamTypeI64())))
	return p
}

// Where adds a filter of the source, beside the range: a lease rule read on
// the server's clock, or a predicate of the SDK's that the methods above do
// not name.
func (p *Page) Where(pred helix.SourcePredicate) *Page {
	p.preds = append(p.preds, pred)
	return p
}

// CreatedRange keeps the nodes whose first write (created_at) is at or
// after the one and at or before the other — a search's created range on a
// page's walk. The zero leaves that side open.
func (p *Page) CreatedRange(after, before time.Time) *Page {
	for _, pred := range createdRangePreds(p.q, &Filter{CreatedAfter: after, CreatedBefore: before}) {
		p.preds = append(p.preds, pred)
	}
	return p
}

// Limit cuts the page to n rows; zero and less (the default) is no limit —
// every row, for a small label.
func (p *Page) Limit(n int) *Page {
	p.limit = n
	return p
}

// Props is what each row carries: the properties asked of the node, `$id`
// among them. The default is `$id` alone. A property the node lacks is
// absent from its row (Row.Has says so).
func (p *Page) Props(names ...string) *Page {
	if len(names) == 0 {
		names = []string{propID}
	}
	p.props = names
	return p
}

func (p *Page) fail(err error) {
	p.err = errors.Join(p.err, err)
}

// name numbers a parameter of the page: in1, in2, eq3, as they come.
func (p *Page) name(prefix string) string {
	p.params++
	return fmt.Sprintf("%s%d", prefix, p.params)
}

// param declares a typed parameter for a value: what the caller declared
// already (a ParamRef, an expression) and an integer are its own — an int,
// an int64, a uint64 within an i64 — and every other value is valueParam's.
func (p *Page) param(name string, value any) any {
	switch v := value.(type) {
	case helix.ParamRef, helix.Expr:
		return v
	case int:
		return p.q.ParamI64(name, int64(v))
	case int64:
		return p.q.ParamI64(name, v)
	case uint64:
		if v > math.MaxInt64 {
			p.fail(fmt.Errorf("%s: %d is beyond an i64", name, v))
			return p.q.ParamI64(name, 0)
		}
		return p.q.ParamI64(name, int64(v))
	default:
		return p.valueParam(name, value)
	}
}

// valueParam declares the parameter of a value that is no integer: a string,
// a float, a bool, or a time (epoch milliseconds). A value of any other type
// fails the page.
func (p *Page) valueParam(name string, value any) any {
	switch v := value.(type) {
	case string:
		return p.q.ParamString(name, v)
	case float64:
		return p.q.ParamF64(name, v)
	case bool:
		return p.q.ParamBool(name, v)
	case time.Time:
		return p.q.ParamI64(name, Millis(v))
	default:
		p.fail(fmt.Errorf("%s: a %T is not a parameter's value", name, value))
		return p.q.ParamI64(name, 0)
	}
}

// request is the read: one entry, `rows`.
func (p *Page) request() (helix.Request, error) {
	if p.err != nil {
		return nil, p.err
	}
	t := helix.G()
	switch len(p.preds) {
	case 0:
		t = t.NWithLabel(p.label)
	case 1:
		t = t.NWithLabelWhere(p.label, p.preds[0])
	default:
		t = t.NWithLabelWhere(p.label, helix.SourceAnd(p.preds...))
	}
	if p.order != "" {
		order := helix.OrderAsc
		if p.desc {
			order = helix.OrderDesc
		}
		t = t.OrderBy(p.order, order)
	}
	if p.limit > 0 {
		t = t.Limit(p.limit)
	}
	if len(p.props) == 0 {
		p.props = []string{propID}
	}
	t = t.ValueMap(p.props...)
	p.q.VarAs("rows", t)
	if err := p.q.Validate(); err != nil {
		return nil, fmt.Errorf("the page's request: %w", err)
	}
	return p.q.Returning("rows"), nil
}

// orEmpty is a list a parameter takes: an empty one for nil.
func orEmpty[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return values
}

// Rows sends the page and gives its rows, in the page's order.
func (r *Repo) Rows(ctx context.Context, p *Page) ([]Row, error) {
	req, err := p.request()
	if err != nil {
		return nil, err
	}
	var out map[string]json.RawMessage
	if err := r.client.Exec(ctx, req, &out); err != nil {
		return nil, mapErr(err)
	}
	rows, err := Rows(out["rows"])
	if err != nil {
		return nil, fmt.Errorf("the page of %s: %w", p.label, err)
	}
	return rows, nil
}

// Lookup reads the nodes of the label whose property equals value — by an
// indexed property (rule 2), or `$id` as an integer. It is a page with one
// equality filter and no order; props is what each row carries.
func (r *Repo) Lookup(ctx context.Context, label, prop string, value any, props ...string) ([]Row, error) {
	return r.Rows(ctx, NewPage(label).Eq(prop, value).Props(props...))
}

// One is Lookup's first row: found is false when nothing matched, and more
// than one row is not this store's question to ask (a unique index answers).
func (r *Repo) One(ctx context.Context, label, prop string, value any, props ...string) (row *Row, found bool, err error) {
	rows, err := r.Lookup(ctx, label, prop, value, props...)
	if err != nil || len(rows) == 0 {
		return nil, false, err
	}
	return &rows[0], true, nil
}
