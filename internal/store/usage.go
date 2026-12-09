package store

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/usage"
)

// The properties of a usage row, as the route reads them.
var usageProps = []string{"day", "role", "kind", "model", "host", "calls", "errors", "texts", "tokens", "no_usage"}

// usageKeySep joins a row's five names into its key.
const usageKeySep = "|"

// Grow is the meter's sink: what a flush holds, sent unawaited.
func (r *Repo) Grow(ctx context.Context, deltas []usage.Delta) error {
	return r.GrowUsage(ctx, deltas, Unawaited())
}

// UsageKey is the key of a row: its five names, in the order of the graph's contract.
func UsageKey(day, role, kind, model, host string) string {
	return strings.Join([]string{day, role, kind, model, host}, usageKeySep)
}

// GrowUsage adds each delta (a usage.Delta: the day's, role's, kind's, model's and host's counts) to the row of its
// key — every row in ONE request: a row that stands is grown where it is
// looked up, and one that does not is made with the delta. A conflict between two writers is the sender's to send
// again (Repo.Send): the request is whole or nothing, so two writers leave the sum of their deltas.
//
// The row records use, not knowledge: the caller sends it unawaited (Unawaited; doc.go, "A sequence of requests" —
// the exception). It grows no counter and writes no audit row, so the change feed never shows it.
func (r *Repo) GrowUsage(ctx context.Context, deltas []usage.Delta, opts ...SendOption) error {
	if len(deltas) == 0 {
		return nil
	}
	w := newWrite("usage_grow")
	for i, d := range deltas {
		v := strconv.Itoa(i)
		key := w.Str("k"+v, UsageKey(d.Day, d.Role, d.Kind, d.Model, d.Host))
		w.Lookup("u"+v, helixdb.LabelUsage, "key", key)
		// The server's add makes an f64, so a row is written one way from its first value.
		w.Unless("n"+v, "u"+v, helix.G().AddN(helixdb.LabelUsage, helix.Props{
			helix.Prop("key", key),
			helix.Prop("day", w.Str("day"+v, d.Day)),
			helix.Prop("role", w.Str("role"+v, d.Role)),
			helix.Prop("kind", w.Str("kind"+v, d.Kind)),
			helix.Prop("model", w.Str("model"+v, d.Model)),
			helix.Prop("host", w.Str("host"+v, d.Host)),
			helix.Prop("calls", helix.F64(float64(d.Calls))),
			helix.Prop("errors", helix.F64(float64(d.Errors))),
			helix.Prop("texts", helix.F64(float64(d.Texts))),
			helix.Prop("tokens", helix.F64(float64(d.Tokens))),
			helix.Prop("no_usage", helix.F64(float64(d.NoUsage))),
		}))
		grow := helix.G().N(helix.NodeVar("u" + v)).Limit(1)
		for prop, n := range map[string]int64{"calls": d.Calls, "errors": d.Errors, "texts": d.Texts, "tokens": d.Tokens, "no_usage": d.NoUsage} {
			grow = grow.SetProperty(prop, helix.ExprProp(prop).Add(helix.ExprVal(float64(n))))
		}
		w.When("g"+v, "u"+v, grow)
	}
	if _, err := r.Send(ctx, w, opts...); err != nil {
		return fmt.Errorf("usage rows: %w", mapErr(err))
	}
	return nil
}

// UsageRow is one row of use — a day, a provider, a kind, a model and a host, with their counts — as the route
// answers it.
type UsageRow struct {
	Day   string `json:"day"`
	Role  string `json:"role"`
	Kind  string `json:"kind"`
	Model string `json:"model"`
	Host  string `json:"host"`
	// Calls is the HTTP exchanges, Errors the ones that failed, Texts what they carried, Tokens what the answers
	// reported and NoUsage the calls whose answer reported none.
	Calls   int64 `json:"calls"`
	Errors  int64 `json:"errors"`
	Texts   int64 `json:"texts"`
	Tokens  int64 `json:"tokens"`
	NoUsage int64 `json:"no_usage"`
}

// UsageRows returns the rows of the days from since on — a day is UTC's — the newest day first, cut to limit (zero or
// less: none). One read with one bound: the range index on `day` from the day before since.
func (r *Repo) UsageRows(ctx context.Context, since time.Time, limit int) ([]UsageRow, error) {
	if limit <= 0 {
		return []UsageRow{}, nil
	}
	before := since.UTC().AddDate(0, 0, -1).Format(time.DateOnly)
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelUsage).After("day", before).Desc("day").Limit(limit).Props(usageProps...))
	if err != nil {
		return nil, opErr("usage rows", err)
	}
	out := make([]UsageRow, len(rows))
	for i := range rows {
		out[i] = UsageRow{
			Day: rows[i].Str("day"), Role: rows[i].Str("role"), Kind: rows[i].Str("kind"),
			Model: rows[i].Str("model"), Host: rows[i].Str("host"),
			Calls:   rows[i].Int64("calls"),
			Errors:  rows[i].Int64("errors"),
			Texts:   rows[i].Int64("texts"),
			Tokens:  rows[i].Int64("tokens"),
			NoUsage: rows[i].Int64("no_usage"),
		}
		if err := rows[i].Err(); err != nil {
			return nil, fmt.Errorf("usage rows: %w", err)
		}
	}
	return out, nil
}
