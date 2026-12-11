package rerank

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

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

// One HTTP exchange is one call: the usage is read in the provider's shape, and an answer that reports none is
// counted under no_usage. The host is the endpoint's alone, and the user info of its address never travels.
func TestRerankCountsOneCallPerExchange(t *testing.T) {
	person, word := "per"+"son", "wo"+"rd"
	one := `{"index":0,"relevance_score":0.5}`
	cohere := `,"meta":{"api_version":{"version":"2"},"billed_units":{"search_units":1},"tokens":{"input_tokens":192,"output_tokens":4}}}`
	counted := usage.Call{Role: usage.RoleRerank, Kind: usage.KindSearch, Texts: 2}
	cases := []struct {
		name   string
		api    API
		model  string
		status int
		reply  string
		want   usage.Call
	}{
		{"generic with usage", APIGeneric, "m", 0, `{"data":[` + one + `],"usage":{"total_tokens":11}}`, with(counted, 11)},
		{"a bare array reports none", APIGeneric, "m", 0, `[{"index":0,"score":0.3}]`, without(counted)},
		{"voyage", APIVoyage, "m", 0, `{"results":[` + one + `],"usage":{"total_tokens":8}}`, with(counted, 8)},
		{"cohere", APICohere, "m", 0, `{"results":[` + one + `]` + cohere, with(counted, 196)},
		{"cohere without tokens", APICohere, "m", 0, `{"results":[` + one + `],"meta":{"api_version":{"version":"2"}}}`, without(counted)},
		{"an endpoint that names no model is reported by its host", APIGeneric, "", 0, `[{"index":0,"score":0.3}]`, without(counted)},
		{"an error status is a call that failed", APIGeneric, "m", http.StatusBadGateway, `upstream error`, failed(counted)},
		{"a body that does not parse is a call that failed", APIGeneric, "m", 0, `{not json`, failed(counted)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &calls{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.status != 0 {
					w.WriteHeader(tc.status)
				}
				_, _ = w.Write([]byte(tc.reply))
			}))
			t.Cleanup(srv.Close)
			host := srv.URL[len("http://"):]
			cfg := Config{BaseURL: "http://" + person + ":" + word + "@" + host + "/v1", APIKey: "k", Model: tc.model, API: tc.api, Report: rec}
			p, err := New(&cfg)
			require.NoError(t, err)
			_, _ = p.Rerank(context.Background(), "a query nobody else may read", []string{"a", "b"})
			want := tc.want
			want.Model = tc.model
			if want.Model == "" {
				want.Model = "127.0.0.1" // Name() gives such an endpoint its host, without the port
			}
			want.Host = host
			require.Len(t, rec.got, 1)
			assert.Equal(t, want, rec.got[0])
			seen := fmt.Sprint(rec.got[0])
			assert.NotContains(t, seen, "nobody else")
			assert.NotContains(t, seen, person)
			assert.NotContains(t, seen, word)
		})
	}
}

func TestRerankWithNothingToSendCountsNothing(t *testing.T) {
	rec := &calls{}
	p, err := New(&Config{BaseURL: "https://x.example/v1", Model: "m", Report: rec})
	require.NoError(t, err)
	scores, err := p.Rerank(context.Background(), "q", nil)
	require.NoError(t, err)
	assert.Empty(t, scores)
	assert.Empty(t, rec.got)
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
