package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// assertSum checks a sum: its counts exactly, and its dollars — nil when no price names them, usd otherwise.
func assertSum(t *testing.T, want, got *UsageSum, usd ...float64) {
	t.Helper()
	usdGot := got.USD
	without := *got
	without.USD = nil
	assert.Equal(t, *want, without)
	if len(usd) == 0 {
		assert.Nil(t, usdGot, "no price: no dollars, the tokens alone")
		return
	}
	require.NotNil(t, usdGot, "a price names dollars — zero among them")
	assert.InDelta(t, usd[0], *usdGot, 1e-9)
}

// The sums are per role and kind — over every row, and over one day's alone — in the order their first row
// stands. The dollars are the tokens at the role's price per million: absent where no price is named, and zero
// dollars shown where the price is zero.
func TestUsageTotalsSumPerRoleAndKind(t *testing.T) {
	rows := []store.UsageRow{
		{Day: "2026-03-04", Role: "embeddings", Kind: "document", Model: "m", Host: "h:1", Calls: 3, Errors: 1, Texts: 12, Tokens: 1000, NoUsage: 1},
		{Day: "2026-03-04", Role: "rerank", Kind: "search", Model: "r", Host: "h:2", Calls: 2, Texts: 20, Tokens: 500},
		{Day: "2026-03-03", Role: "embeddings", Kind: "document", Model: "m", Host: "h:1", Calls: 5, Texts: 30, Tokens: 1_500_000},
		{Day: "2026-03-03", Role: "embeddings", Kind: "query", Model: "m", Host: "h:1", Calls: 1, Texts: 1, Tokens: 40},
	}
	price, zero := 2.0, 0.0

	totals := usageTotals(rows, "", UsagePrices{Embeddings: &price})
	require.Len(t, totals, 3, "one a role and kind, whatever the models and the hosts")
	assertSum(t, &UsageSum{Role: "embeddings", Kind: "document", Calls: 8, Errors: 1, Texts: 42, Tokens: 1_501_000, NoUsage: 1}, &totals[0], 3.002)
	assertSum(t, &UsageSum{Role: "rerank", Kind: "search", Calls: 2, Texts: 20, Tokens: 500}, &totals[1])
	assertSum(t, &UsageSum{Role: "embeddings", Kind: "query", Calls: 1, Texts: 1, Tokens: 40}, &totals[2], 0.00008)

	today := usageTotals(rows, "2026-03-04", UsagePrices{Embeddings: &price, Rerank: &zero})
	require.Len(t, today, 2, "the other day's rows are not in today's sums")
	assertSum(t, &UsageSum{Role: "embeddings", Kind: "document", Calls: 3, Errors: 1, Texts: 12, Tokens: 1000, NoUsage: 1}, &today[0], 0.002)
	assertSum(t, &UsageSum{Role: "rerank", Kind: "search", Calls: 2, Texts: 20, Tokens: 500}, &today[1], 0)

	assert.Equal(t, []UsageSum{}, usageTotals(nil, "", UsagePrices{}), "no rows: empty sums, never none")
	assert.Equal(t, []UsageSum{}, usageTotals(rows, "2026-01-01", UsagePrices{}), "a day no row is of")
	assert.Nil(t, (UsagePrices{}).of("embeddings"))
	assert.Nil(t, (UsagePrices{Rerank: &price}).of("embeddings"), "the reranker's price is not the embeddings'")
	assert.Nil(t, (UsagePrices{Embeddings: &price}).of("other"))
}

// The answer's order: the newest day first, and inside a day by role, kind, model and host.
func TestUsageRowsAreOrderedNewestDayFirst(t *testing.T) {
	rows := []store.UsageRow{
		{Day: "2026-03-03", Role: "rerank", Kind: "search", Model: "r", Host: "h:2"},
		{Day: "2026-03-04", Role: "embeddings", Kind: "query", Model: "m", Host: "h:1"},
		{Day: "2026-03-04", Role: "embeddings", Kind: "document", Model: "m", Host: "h:2"},
		{Day: "2026-03-04", Role: "embeddings", Kind: "document", Model: "m", Host: "h:1"},
		{Day: "2026-03-04", Role: "embeddings", Kind: "document", Model: "a", Host: "h:1"},
	}
	orderUsageRows(rows)
	keys := make([]string, 0, len(rows))
	for _, r := range rows {
		keys = append(keys, r.Day+" "+r.Role+" "+r.Kind+" "+r.Model+" "+r.Host)
	}
	assert.Equal(t, []string{
		"2026-03-04 embeddings document a h:1",
		"2026-03-04 embeddings document m h:1",
		"2026-03-04 embeddings document m h:2",
		"2026-03-04 embeddings query m h:1",
		"2026-03-03 rerank search r h:2",
	}, keys)
}
