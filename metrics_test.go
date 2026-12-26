package capsa

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/metrics"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// metricsServer is a started server on the test store, with a fake provider.
func metricsServer(t *testing.T) *Server {
	t.Helper()
	srv := NewServer(&Config{DatabaseURL: urlLocalDatabase, EmbeddingsModel: providerFake}, embedtest.NewFake(store.VectorDim))
	require.NoError(t, srv.Start(context.Background(), teststore.Store(t), quietLogger()))
	return srv
}

// ask sends one request to the server's handler from peer under host.
func ask(t *testing.T, h http.Handler, method, target, body, peer, host string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.RemoteAddr, req.Host = peer, host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// parseScrape reads a body of /metrics as the text format and gives each line's value by its whole name, labels
// included (`name{a="b"}`). A comment, a HELP or a TYPE line is skipped; the last line ends with a line feed.
func parseScrape(t *testing.T, body string) map[string]float64 {
	t.Helper()
	require.True(t, strings.HasSuffix(body, "\n"), "the last line ends with a line feed")
	out := make(map[string]float64)
	for line := range strings.SplitSeq(strings.TrimSuffix(body, "\n"), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		name, value, found := strings.Cut(line, " ")
		require.True(t, found, "a value on the line %q", line)
		v, err := strconv.ParseFloat(value, 64)
		require.NoError(t, err, "the value on the line %q", line)
		_, twice := out[name]
		require.False(t, twice, "the line %q stands once", name)
		out[name] = v
	}
	return out
}

const (
	metricsInside  = "127.0.0.1:4000"
	metricsOutside = "192.0.2.1:1234"
)

// GET /metrics answers the Prometheus text format to a loopback peer under a loopback name, with no bearer and no
// cookie; a wrong method answers as the twins of the loopback routes do; any other peer gets the mux's own 404,
// as an unknown path does.
func TestMetricsAnswerPrometheusOnLoopbackAlone(t *testing.T) {
	h := metricsServer(t).Handler()
	ok := ask(t, h, http.MethodGet, "/metrics", "", metricsInside, "127.0.0.1:8116")
	require.Equal(t, http.StatusOK, ok.Code)
	assert.Equal(t, metrics.ContentType, ok.Header().Get("Content-Type"))
	assert.Less(t, ok.Body.Len(), metrics.MaxBody)
	assert.True(t, strings.HasPrefix(ok.Body.String(), "# HELP capsa_go_goroutines Number of goroutines that currently exist.\n"), "the body's first line")
	for name := range parseScrape(t, ok.Body.String()) {
		assert.True(t, strings.HasPrefix(name, "capsa_"), "a series of capsa alone: %s", name)
	}

	head := ask(t, h, http.MethodHead, "/metrics", "", metricsInside, "localhost:8116")
	assert.Equal(t, http.StatusOK, head.Code)
	assert.Equal(t, metrics.ContentType, head.Header().Get("Content-Type"))

	wrong := ask(t, h, http.MethodPost, "/metrics", "", metricsInside, "127.0.0.1:8116")
	assert.Equal(t, http.StatusMethodNotAllowed, wrong.Code, "a wrong method keeps the mux's 405")
	assert.Equal(t, "GET, HEAD", wrong.Header().Get("Allow"))

	for _, host := range []string{"127.0.0.1:8116", "console.example.test:8116"} {
		unknown := ask(t, h, http.MethodGet, "/no-such-path", "", metricsOutside, host)
		require.Equal(t, http.StatusNotFound, unknown.Code)
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete} {
			refused := ask(t, h, method, "/metrics", "", metricsOutside, host)
			assert.Equal(t, http.StatusNotFound, refused.Code, "%s from %s", method, host)
			assert.Equal(t, unknown.Body.String(), refused.Body.String(), "%s from %s is an unknown path", method, host)
		}
	}
	// A loopback peer under another name in Host is served nothing, as on every loopback route.
	otherHost := ask(t, h, http.MethodGet, "/metrics", "", metricsInside, "capsa.internal:8116")
	assert.Equal(t, http.StatusNotFound, otherHost.Code)
	assert.Equal(t, "404 page not found\n", otherHost.Body.String())
}

// Every request is counted by its method, by the pattern of its route and by the class of its status, and its
// duration is observed. Nothing a request carried stands in a body: not its path, not a slug in it, not a token's
// value in its query, not a login in its body.
func TestRequestsAreCountedByThePatternOfTheirRoute(t *testing.T) {
	h := metricsServer(t).Handler()
	const slug, token, login = "a-base-nobody-scrapes", "a-token-value-nobody-scrapes", "a.login"
	scrape := func() map[string]float64 {
		return parseScrape(t, ask(t, h, http.MethodGet, "/metrics", "", metricsInside, "127.0.0.1:8116").Body.String())
	}
	before := scrape()
	ask(t, h, http.MethodGet, "/healthz", "", metricsInside, "127.0.0.1:8116")
	ask(t, h, http.MethodGet, "/healthz", "", metricsInside, "127.0.0.1:8116")
	ask(t, h, http.MethodGet, "/no-such-path?"+token+"="+login, "", metricsInside, "127.0.0.1:8116")
	ask(t, h, http.MethodGet, "/api/admin/bundles/"+slug+"/concepts", "", metricsInside, "127.0.0.1:8116")
	ask(t, h, http.MethodPost, "/api/admin/login", `{"login":"`+login+`","password":"`+token+`"}`, metricsInside, "127.0.0.1:8116")
	ask(t, h, http.MethodPut, "/metrics", "", metricsInside, "127.0.0.1:8116")
	after := scrape()

	moved := func(line string) float64 { return after[line] - before[line] }
	for _, line := range []string{
		`capsa_http_requests_total{method="GET",route="/healthz",status="2xx"}`,
		`capsa_http_request_duration_seconds_count{method="GET",route="/healthz",status="2xx"}`,
	} {
		assert.GreaterOrEqual(t, moved(line), 2.0, line)
	}
	for line, want := range map[string]float64{
		`capsa_http_requests_total{method="GET",route="other",status="4xx"}`:                              1,
		`capsa_http_requests_total{method="GET",route="/api/admin/bundles/{slug}/concepts",status="4xx"}`: 1,
		`capsa_http_requests_total{method="POST",route="/api/admin/login",status="4xx"}`:                  1,
		`capsa_http_requests_total{method="PUT",route="other",status="4xx"}`:                              1,
		`capsa_http_requests_total{method="GET",route="/metrics",status="2xx"}`:                           1, // the scrape before: a body counts the requests before it
	} {
		assert.GreaterOrEqual(t, moved(line), want, line)
	}
	// The buckets: the last takes every observation, and the count is its own.
	assert.GreaterOrEqual(t, moved(`capsa_http_request_duration_seconds_bucket{method="GET",route="/healthz",status="2xx",le="+Inf"}`), 2.0)
	assert.Greater(t, moved(`capsa_http_request_duration_seconds_sum{method="GET",route="/healthz",status="2xx"}`), 0.0)

	body := ask(t, h, http.MethodGet, "/metrics", "", metricsInside, "127.0.0.1:8116").Body.String()
	for _, secret := range []string{slug, token, login} {
		assert.NotContains(t, body, secret)
	}
	for line := range parseScrape(t, body) {
		if _, rest, found := strings.Cut(line, `route="`); found {
			value, _, _ := strings.Cut(rest, `"`)
			assert.True(t, value == "other" || !strings.Contains(value, " "), "the label is a pattern, never a request's path: %s", line)
		}
	}
}

// The two gauges of the store are declared by a server alone and read the store at every scrape: without a provider
// a write leaves its chunks waiting for a vector, and a server with a provider gives them theirs. An audit row this
// process wrote is counted with the write that carried it.
func TestTheGaugesOfTheStoreAreReadAtAScrape(t *testing.T) {
	assert.NotContains(t, string(metrics.NewRegistry().Body()), "capsa_pending_chunks", "no server, no gauge of the store")
	st := teststore.Store(t)
	bare := NewServer(&Config{DatabaseURL: urlLocalDatabase}, nil)
	require.NoError(t, bare.Start(context.Background(), st, quietLogger()))
	h := bare.Handler()
	scrape := func() map[string]float64 {
		return parseScrape(t, ask(t, h, http.MethodGet, "/metrics", "", metricsInside, "127.0.0.1:8116").Body.String())
	}
	_, writer, err := bare.svc.Tokens().CreateToken(context.Background(), "test", "gauges", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	before := scrape()
	_, _, err = bare.svc.PutConcept(context.Background(), writer, "gauges", "notes/waiting",
		"---\ntype: Convention\ntitle: Waiting\nstatus: stable\n---\nA body that waits for its vector.\n")
	require.NoError(t, err)
	waiting := scrape()
	assert.Greater(t, waiting["capsa_pending_chunks"], before["capsa_pending_chunks"], "the chunks of the write wait for a vector")
	assert.InDelta(t, 1, waiting["capsa_audit_rows_total"]-before["capsa_audit_rows_total"], 0, "the write carried one row")

	// A server with a provider over the same store: its pass gives the waiting chunks their vectors, and the gauges
	// read its service — the last wired.
	with := NewServer(&Config{DatabaseURL: urlLocalDatabase, EmbeddingsModel: providerFake}, embedtest.NewFake(store.VectorDim))
	require.NoError(t, with.Start(context.Background(), st, quietLogger()))
	pass, err := with.svc.IndexPass(context.Background(), 256)
	require.NoError(t, err)
	assert.Zero(t, pass.Failed)
	after := scrape()
	assert.Zero(t, after["capsa_pending_chunks"], "the pass gave them their vectors")
	assert.Zero(t, after["capsa_stale_embeddings"])
}
