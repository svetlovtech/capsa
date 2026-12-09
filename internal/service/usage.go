package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/usage"
)

// The days GET /api/admin/usage answers: today in UTC and the days before it.
const (
	MinUsageDays     = 1
	MaxUsageDays     = 366
	DefaultUsageDays = 30
	// usageRowsLimit is the read's one bound: a row a day, role, kind, model and host, the newest day first.
	usageRowsLimit = 10000
	// tokensPerMillion is what a price is named for.
	tokensPerMillion = 1e6
)

// ErrInvalidUsageDays marks a number of days outside MinUsageDays and MaxUsageDays.
var ErrInvalidUsageDays = errors.New("capsa: days must be from 1 to 366")

// UsageView is the answer of GET /api/admin/usage: what the providers were asked, counted per day.
type UsageView struct {
	// Days is how many days were asked, today included.
	Days int `json:"days"`
	// Prices are the operator's figures, in USD per million tokens: a role's is present when its setting is set.
	Prices UsagePrices `json:"prices"`
	// Rows is one row a day, role, kind, model and host: the newest day first, and inside a day by role, kind,
	// model and host.
	Rows []store.UsageRow `json:"rows"`
	// RowsCut says the read reached its bound: rows older than these may be left out, and the sums are of the
	// rows answered.
	RowsCut bool `json:"rows_cut,omitempty"`
	// Totals are the sums per role and kind over the rows; Today the same sums over the current day alone.
	Totals []UsageSum `json:"totals"`
	Today  []UsageSum `json:"today"`
}

// UsagePrices are the prices the operator named, in USD per million tokens. capsa knows no provider's price.
type UsagePrices struct {
	Embeddings *float64 `json:"embeddings,omitempty"`
	Rerank     *float64 `json:"rerank,omitempty"`
}

// of is the price of a role: nil when none is named.
func (p UsagePrices) of(role string) *float64 {
	switch role {
	case usage.RoleEmbeddings.String():
		return p.Embeddings
	case usage.RoleRerank.String():
		return p.Rerank
	}
	return nil
}

// UsageSum is what the rows of one role and one kind add up to. USD is the tokens at the role's price per
// million: absent when no price is set — the tokens then stand alone.
type UsageSum struct {
	Role    string   `json:"role"`
	Kind    string   `json:"kind"`
	Calls   int64    `json:"calls"`
	Errors  int64    `json:"errors"`
	Texts   int64    `json:"texts"`
	Tokens  int64    `json:"tokens"`
	NoUsage int64    `json:"no_usage"`
	USD     *float64 `json:"usd,omitempty"`
}

// Usage answers what the providers were asked over the days asked — at's day in UTC and the days before it: the
// rows, the sums per role and kind over them, and the same sums over at's day alone. One read, bounded. The
// dollars are an estimate at the prices the operator named; with none, the tokens stand alone.
func (s *Service) Usage(ctx context.Context, days int, at time.Time) (*UsageView, error) {
	if days < MinUsageDays || days > MaxUsageDays {
		return nil, fmt.Errorf("%w, got %d", ErrInvalidUsageDays, days)
	}
	utc := at.UTC()
	today := time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
	rows, err := s.repo.UsageRows(ctx, today.AddDate(0, 0, -(days-1)), usageRowsLimit)
	if err != nil {
		return nil, wrap("usage rows", err)
	}
	orderUsageRows(rows)
	prices := UsagePrices{Embeddings: s.cfg.EmbeddingsUSDPerMTok, Rerank: s.cfg.RerankUSDPerMTok}
	return &UsageView{
		Days:    days,
		Prices:  prices,
		Rows:    rows,
		RowsCut: len(rows) == usageRowsLimit,
		Totals:  usageTotals(rows, "", prices),
		Today:   usageTotals(rows, today.Format(time.DateOnly), prices),
	}, nil
}

// orderUsageRows sorts the rows in the answer's order: the newest day first, and inside a day by role, kind,
// model and host. The comparison runs over their indexes: a row is too large a value to hand to a comparator.
func orderUsageRows(rows []store.UsageRow) {
	order := make([]int, len(rows))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(i, j int) int { return compareUsageRows(&rows[i], &rows[j]) })
	sorted := make([]store.UsageRow, len(rows))
	for to, from := range order {
		sorted[to] = rows[from]
	}
	copy(rows, sorted)
}

// compareUsageRows says which of two rows comes first: the newest day, then by role, kind, model and host.
func compareUsageRows(a, b *store.UsageRow) int {
	if c := cmp.Compare(b.Day, a.Day); c != 0 {
		return c
	}
	return cmp.Or(
		cmp.Compare(a.Role, b.Role),
		cmp.Compare(a.Kind, b.Kind),
		cmp.Compare(a.Model, b.Model),
		cmp.Compare(a.Host, b.Host),
	)
}

// usageTotals sums the rows of one day by role and kind, in the order their first row stands; an empty day is
// every day. USD is left absent where the role has no price.
func usageTotals(rows []store.UsageRow, day string, prices UsagePrices) []UsageSum {
	out := []UsageSum{}
	at := map[[2]string]int{}
	for _, r := range rows {
		if day != "" && r.Day != day {
			continue
		}
		key := [2]string{r.Role, r.Kind}
		i, seen := at[key]
		if !seen {
			i = len(out)
			at[key] = i
			out = append(out, UsageSum{Role: r.Role, Kind: r.Kind})
		}
		t := &out[i]
		t.Calls += r.Calls
		t.Errors += r.Errors
		t.Texts += r.Texts
		t.Tokens += r.Tokens
		t.NoUsage += r.NoUsage
	}
	for i := range out {
		if p := prices.of(out[i].Role); p != nil {
			usd := float64(out[i].Tokens) * *p / tokensPerMillion
			out[i].USD = &usd
		}
	}
	return out
}
