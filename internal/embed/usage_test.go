package embed

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/usage"
)

// calls is a usage.Reporter that keeps what it was told.
type calls struct {
	mu  sync.Mutex
	got []usage.Call
}

func (c *calls) Report(call usage.Call) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.got = append(c.got, call)
}

// metered is a provider over an endpoint that answers every request with one status (0 = 200) and one body, its
// calls kept by rec. The address is prefixed, so that a test can put a user info before the host. The host alone —
// what a call is reported with — is returned.
func metered(t *testing.T, rec *calls, prefix string, status int, answer string, cfg *OpenAIConfig) (p *OpenAI, host string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if status != 0 {
			w.WriteHeader(status)
		}
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	host = srv.URL[len("http://"):]
	cfg.BaseURL = "http://" + prefix + host + "/v1"
	cfg.Model = "m"
	cfg.Dim = 3
	cfg.Report = rec
	var err error
	p, err = NewOpenAI(cfg)
	require.NoError(t, err)
	p.backoff = time.Millisecond
	return p, host
}

// One HTTP exchange is one call: answered or failed, with the tokens the answer reported or none. The user info of
// the address never travels with a call.
func TestOpenAICountsOneCallPerExchange(t *testing.T) {
	person, word := "per"+"son", "wo"+"rd"
	ok := `{"data":[{"index":0,"embedding":[1,0,0]}]}`
	one := usage.Call{Role: usage.RoleEmbeddings, Kind: usage.KindDocument, Texts: 1}
	cases := []struct {
		name   string
		status int
		answer string
		kind   Kind
		want   []usage.Call
	}{
		{"an answer with usage", 0, `{"data":[{"index":0,"embedding":[1,0,0]}],"usage":{"prompt_tokens":7,"total_tokens":7}}`, Document,
			[]usage.Call{with(one, 7)}},
		{"an answer without usage is counted under no_usage", 0, ok, Document, []usage.Call{without(one)}},
		{"a query is of its own kind", 0, ok, Query,
			[]usage.Call{{Role: usage.RoleEmbeddings, Kind: usage.KindQuery, Texts: 1, NoUsage: true}}},
		{"a client error is a call that failed, asked once", http.StatusBadRequest, `{"error":{"message":"no"}}`, Document,
			[]usage.Call{failed(one)}},
		{"every attempt of a retried request is a call", http.StatusTooManyRequests,
			`{"error":{"message":"slow"},"usage":{"prompt_tokens":3,"total_tokens":3}}`, Document,
			[]usage.Call{failedWith(one, 3), failedWith(one, 3), failedWith(one, 3)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &calls{}
			p, host := metered(t, rec, person+":"+word+"@", tc.status, tc.answer, &OpenAIConfig{})
			_, _ = p.Embed(context.Background(), []string{"one text"}, tc.kind)
			require.Len(t, rec.got, len(tc.want))
			for i, want := range tc.want {
				want.Model, want.Host = "m", host
				assert.Equal(t, want, rec.got[i])
			}
		})
	}
}

// A batch that runs out of time is split: the exchange that ran out is a call that failed, and each half is one too.
func TestOpenAICountsASplitAsItsExchanges(t *testing.T) {
	rec := &calls{}
	end := &sized{max: 2}
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: "http://stub/v1", Model: "m", Dim: 3, Batch: 4,
		Client: &http.Client{Transport: end}, Report: rec})
	require.NoError(t, err)
	_, err = p.Embed(context.Background(), numbered(4), Document)
	require.NoError(t, err)
	assert.Equal(t, []int{4, 2, 2}, end.asked)
	one := usage.Call{Role: usage.RoleEmbeddings, Kind: usage.KindDocument, Model: "m", Host: "stub"}
	assert.Equal(t, []usage.Call{
		failed(of(one, 4)),
		without(of(one, 2)),
		without(of(one, 2)),
	}, rec.got)
}

// A query answered from the cache sends nothing and counts nothing; the first asking is one call, of the query's kind.
func TestOpenAICachedQueryIsNotAskedAgain(t *testing.T) {
	rec := &calls{}
	p, host := metered(t, rec, "", 0, `{"data":[{"index":0,"embedding":[1,0,0]}]}`, &OpenAIConfig{})
	c := NewCached(p, 8)
	_, err := c.Embed(context.Background(), []string{"a query"}, Query)
	require.NoError(t, err)
	_, err = c.Embed(context.Background(), []string{"a query"}, Query)
	require.NoError(t, err)
	want := usage.Call{Role: usage.RoleEmbeddings, Kind: usage.KindQuery, Model: "m", Host: host, Texts: 1, NoUsage: true}
	assert.Equal(t, []usage.Call{want}, rec.got)
}

// The fallback endpoint's exchange is a call of its own host.
func TestOpenAIFallbackCountsOnItsOwnHost(t *testing.T) {
	rec := &calls{}
	primary, first := metered(t, rec, "", http.StatusServiceUnavailable, `{"error":{"message":"down"}}`, &OpenAIConfig{Attempts: 1})
	secondary, second := metered(t, rec, "", 0, `{"data":[{"index":0,"embedding":[1,0,0]}]}`, &OpenAIConfig{Attempts: 1})
	_, err := NewFailover(primary, secondary, second).Embed(context.Background(), []string{"one text"}, Document)
	require.NoError(t, err)
	one := usage.Call{Role: usage.RoleEmbeddings, Kind: usage.KindDocument, Model: "m", Texts: 1}
	assert.Equal(t, []usage.Call{failed(of(at(one, first), 1)), without(at(one, second))}, rec.got)
}

// A call, an error and an answer carry nothing of a text that was sent.
func TestOpenAICallCarriesNoText(t *testing.T) {
	const text = "a text nobody else may read"
	rec := &calls{}
	p, _ := metered(t, rec, "", http.StatusForbidden, `{"error":{"message":"refused"}}`, &OpenAIConfig{})
	vecs, err := p.Embed(context.Background(), []string{text}, Document)
	require.Error(t, err)
	require.Len(t, rec.got, 1)
	for _, seen := range []string{err.Error(), fmt.Sprint(rec.got[0]), fmt.Sprint(vecs)} {
		assert.NotContains(t, seen, text)
	}
}

// with is the call of an answer that reported tokens; without, of one that reported none; failed, of a failed
// exchange.
func with(c usage.Call, tokens int64) usage.Call {
	c.Tokens = tokens
	return c
}

func without(c usage.Call) usage.Call {
	c.NoUsage = true
	return c
}

func failed(c usage.Call) usage.Call {
	c.Failed, c.NoUsage = true, true
	return c
}

// of is the call of a request that carried texts texts; at, one sent to an endpoint's host.
func of(c usage.Call, texts int) usage.Call {
	c.Texts = texts
	return c
}

func at(c usage.Call, host string) usage.Call {
	c.Host = host
	return c
}

// failedWith is the call of a failed exchange whose answer reported tokens.
func failedWith(c usage.Call, tokens int64) usage.Call {
	c.Failed, c.Tokens = true, tokens
	return c
}
