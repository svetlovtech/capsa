package metrics

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// parsed is one line of a body: its name, its labels and its value.
type parsed struct {
	name   string
	labels map[string]string
	value  float64
}

// parseBody reads a body as the text format: every line is a comment, a HELP or a TYPE line, or
// `name{labels} value`; the last line ends with a line feed. It gives the samples by their line, whole
// (`name{a="b"}`), and the help and the type of each family.
func parseBody(t *testing.T, body string) (samples map[string]parsed, help, typ map[string]string) {
	t.Helper()
	require.True(t, strings.HasSuffix(body, "\n"), "the last line ends with a line feed")
	samples, help, typ = make(map[string]parsed), make(map[string]string), make(map[string]string)
	for i, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "# HELP "):
			name, text, _ := strings.Cut(strings.TrimPrefix(line, "# HELP "), " ")
			_, twice := help[name]
			require.False(t, twice, "line %d: one HELP for %s", i+1, name)
			help[name] = text
		case strings.HasPrefix(line, "# TYPE "):
			name, kind, _ := strings.Cut(strings.TrimPrefix(line, "# TYPE "), " ")
			_, twice := typ[name]
			require.False(t, twice, "line %d: one TYPE for %s", i+1, name)
			typ[name] = kind
			require.Contains(t, []string{"counter", "gauge", "histogram", "summary", "untyped"}, kind, "line %d", i+1)
		default:
			name, rest, ok := strings.Cut(line, " ")
			require.True(t, ok, "line %d: a value", i+1)
			s := parsed{name: name, labels: make(map[string]string)}
			if head, labels, found := strings.Cut(name, "{"); found {
				require.True(t, strings.HasSuffix(labels, "}"), "line %d: the labels close", i+1)
				s.name = head
				for pair := range strings.SplitSeq(strings.TrimSuffix(labels, "}"), ",") {
					k, v, found := strings.Cut(pair, `="`)
					require.True(t, found && strings.HasSuffix(v, `"`) && k != "", "line %d: a label pair", i+1)
					s.labels[k] = strings.TrimSuffix(v, `"`)
				}
			}
			v, err := strconv.ParseFloat(rest, 64)
			require.NoError(t, err, "line %d: the value", i+1)
			s.value = v
			_, twice := samples[name]
			require.False(t, twice, "line %d: %s stands once", i+1, name)
			samples[name] = s
		}
	}
	return samples, help, typ
}

var routeLabels = []Label{{Name: "route", Values: []string{"/healthz", "other"}}, {Name: "status", Values: []string{"2xx", "4xx"}}}

// The body parses, each family has its HELP and its TYPE, and a series that moved stands in the next body.
func TestTheBodyIsTheTextFormatAndTheCountsMove(t *testing.T) {
	r := NewRegistry()
	requests := r.Counters("capsa_http_requests_total", "The HTTP requests, by the pattern of the route and the class of the status.", routeLabels...)
	durations := r.Histograms("capsa_http_request_duration_seconds", "The duration of an HTTP request in seconds.", []float64{0.01, 0.5, 10}, routeLabels...)
	r.Gauge("capsa_heat", "A number read at the scrape.", func() float64 { return 42 })

	before, _, _ := parseBody(t, string(r.Body()))
	_, counted := before[`capsa_http_requests_total{route="/healthz",status="2xx"}`]
	assert.False(t, counted, "a series nobody moved stands in no body")

	requests.With("/healthz", "2xx").Inc()
	requests.With("/healthz", "2xx").Inc()
	requests.With("/healthz", "2xx").Add(3)
	requests.With("/healthz", "2xx").Add(0)
	requests.With("/healthz", "2xx").Add(-1)
	requests.With("other", "4xx").Inc()
	for _, v := range []float64{0.0078125, 0.25, 3.125} {
		durations.With("/healthz", "2xx").Observe(v)
	}

	body := string(r.Body())
	after, help, typ := parseBody(t, body)
	assert.Equal(t, 5.0, after[`capsa_http_requests_total{route="/healthz",status="2xx"}`].value)
	assert.Equal(t, map[string]string{"route": "/healthz", "status": "2xx"}, after[`capsa_http_requests_total{route="/healthz",status="2xx"}`].labels)
	assert.Equal(t, 1.0, after[`capsa_http_requests_total{route="other",status="4xx"}`].value)
	assert.Equal(t, 42.0, after["capsa_heat"].value)
	assert.Equal(t, "The HTTP requests, by the pattern of the route and the class of the status.", help["capsa_http_requests_total"])
	assert.Equal(t, "counter", typ["capsa_http_requests_total"])
	assert.Equal(t, "histogram", typ["capsa_http_request_duration_seconds"])
	assert.Equal(t, "gauge", typ["capsa_heat"])

	const bucket = `capsa_http_request_duration_seconds_bucket{route="/healthz",status="2xx",le="`
	const sum = `capsa_http_request_duration_seconds_sum{route="/healthz",status="2xx"}`
	// The buckets stand in the body in their increasing order, +Inf after them, then the sum and the count.
	assert.Contains(t, body, bucket+`0.01"} 1`+"\n"+bucket+`0.5"} 2`+"\n"+bucket+`10"} 3`+"\n"+bucket+`+Inf"} 3`+"\n"+
		sum+" 3.3828125\n"+`capsa_http_request_duration_seconds_count{route="/healthz",status="2xx"} 3`+"\n")
	assert.Equal(t, 3.0, after[`capsa_http_request_duration_seconds_count{route="/healthz",status="2xx"}`].value)
}

// The rule: a label's value is declared by the code, or the series is refused — and nothing of it reaches a body.
func TestASeriesIsDeclaredOrRefused(t *testing.T) {
	r := NewRegistry()
	tools := r.Counters("capsa_mcp_tool_calls_total", "The calls of a tool.", Label{Name: "tool", Values: []string{"memory_search"}})
	tools.With("memory_search").Inc()
	undelivered := tools.With("memory_store")
	require.Nil(t, undelivered, "a tool the catalog does not hold")
	undelivered.Inc()
	undelivered.Add(2)
	tools.With("memory_search", "once more").Inc()
	tools.With().Inc()

	body := string(r.Body())
	samples, _, _ := parseBody(t, body)
	assert.Len(t, samples, 5, "the goroutines, the memory, the CPU, the one tool and the refused")
	assert.Equal(t, 1.0, samples[`capsa_mcp_tool_calls_total{tool="memory_search"}`].value)
	assert.NotContains(t, body, "memory_store")
	assert.Equal(t, 3.0, samples["capsa_metrics_undeclared_total"].value)
	assert.Equal(t, int64(0), undelivered.Value())
}

// The rule of the document: a slug, a token's value and a login that reach a label never stand in a body.
func TestNoValueOfARequestStandsInTheBody(t *testing.T) {
	slug, token, login := "a-base-of-someone", "a-value-read-from-an-authorization-header", "a.person"
	r := NewRegistry()
	requests := r.Counters("capsa_http_requests_total", "The HTTP requests.", Label{Name: "route", Values: []string{"/api/admin/bundles/{slug}", "other"}})
	// A caller that mistakes a request's path for the pattern of its route.
	requests.With("/api/admin/bundles/" + slug + "?q=" + token).Inc()
	requests.With("other").Inc()
	tools := r.Counters("capsa_mcp_tool_calls_total", "The calls of a tool.", Label{Name: "tool", Values: []string{"memory_search"}})
	tools.With(token).Inc()
	logins := r.Counters("capsa_logins_total", "A family whose label is declared by nobody.", Label{Name: "login"})
	logins.With(login).Inc()

	body := string(r.Body())
	for _, secret := range []string{slug, token, login} {
		assert.NotContains(t, body, secret)
	}
	assert.Contains(t, body, `capsa_http_requests_total{route="other"} 1`+"\n")
	assert.Contains(t, body, "capsa_metrics_undeclared_total 3\n")
}

// A name declared again is the family that stands; another shape under a name stops the process.
func TestAFamilyIsDeclaredOnce(t *testing.T) {
	r := NewRegistry()
	first := r.Counters("capsa_mcp_tool_calls_total", "The calls of a tool.", Label{Name: "tool", Values: []string{"memory_search"}})
	second := r.Counters("capsa_mcp_tool_calls_total", "The calls of a tool.", Label{Name: "tool", Values: []string{"memory_search", "memory_get"}})
	first.With("memory_search").Inc()
	second.With("memory_get").Inc()
	samples, _, _ := parseBody(t, string(r.Body()))
	assert.Equal(t, 1.0, samples[`capsa_mcp_tool_calls_total{tool="memory_search"}`].value)
	assert.Equal(t, 1.0, samples[`capsa_mcp_tool_calls_total{tool="memory_get"}`].value)
	assert.Panics(t, func() {
		r.Counters("capsa_mcp_tool_calls_total", "The calls of a tool.", Label{Name: "tool_name", Values: []string{"memory_search"}})
	})
	assert.Panics(t, func() {
		r.Gauge("capsa_mcp_tool_calls_total", "The calls of a tool.", func() float64 { return 0 })
	})
}

// A value with the format's characters is written escaped, and a help too.
func TestTheFormatsCharactersAreEscaped(t *testing.T) {
	r := NewRegistry()
	r.Counters("capsa_paths_total", `A help with a \ and a `+"\nline feed.", Label{Name: "path", Values: []string{`C:\DIR`}}).With(`C:\DIR`).Inc()
	body := string(r.Body())
	assert.Contains(t, body, "# HELP capsa_paths_total A help with a \\\\ and a \\nline feed.\n")
	assert.Contains(t, body, `capsa_paths_total{path="C:\\DIR"} 1`+"\n")
	parseBody(t, body)
}

// Whatever is counted, a body is under MaxBody and parses: the series are written whole until it is reached.
func TestTheBodyStaysUnderItsBound(t *testing.T) {
	r := NewRegistry()
	values := make([]string, 200)
	for i := range values {
		values[i] = fmt.Sprintf("value-%03d-%s", i, strings.Repeat("x", 96))
	}
	wide := r.Counters("capsa_wide_total", "A family of many series.", Label{Name: "a", Values: values}, Label{Name: "b", Values: values})
	for i := range values {
		for j := range values {
			wide.With(values[i], values[j]).Inc()
		}
	}
	body := r.Body()
	assert.LessOrEqual(t, len(body), MaxBody)
	samples, _, _ := parseBody(t, string(body))
	assert.Greater(t, len(samples), 1000, "as many series as fit")
	assert.Contains(t, string(body), "capsa_go_goroutines ", "the process's series stand first")
	assert.Contains(t, string(body), "capsa_metrics_undeclared_total 0\n", "and the refused with them")
}

// The handler answers the content type of the format and the body.
func TestHandlerAnswersTheTextFormat(t *testing.T) {
	h := NewRegistry().Handler()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, "http://127.0.0.1:8/metrics", http.NoBody))
		assert.Equal(t, http.StatusOK, rec.Code, method)
		assert.Equal(t, ContentType, rec.Header().Get("Content-Type"), method)
		assert.True(t, strings.HasPrefix(rec.Body.String(), "# HELP capsa_go_goroutines Number of goroutines that currently exist.\n"), method)
	}
}

// The process's three series stand in a body: the goroutines are counted, the CPU and the memory are the OS's.
func TestTheProcessSeriesAreTheOS(t *testing.T) {
	samples, _, _ := parseBody(t, string(NewRegistry().Body()))
	assert.Greater(t, samples["capsa_go_goroutines"].value, 0.0)
	assert.GreaterOrEqual(t, samples["capsa_process_cpu_seconds_total"].value, 0.0)
	assert.Greater(t, samples["capsa_process_resident_memory_bytes"].value, 0.0)
	_, help, typ := parseBody(t, string(NewRegistry().Body()))
	assert.Equal(t, "counter", typ["capsa_process_cpu_seconds_total"])
	assert.Equal(t, "gauge", typ["capsa_process_resident_memory_bytes"])
	assert.Equal(t, "gauge", typ["capsa_go_goroutines"])
	assert.Equal(t, "Total user and system CPU time spent in seconds.", help["capsa_process_cpu_seconds_total"])
}

// Series move from many goroutines while a body is read: every move is counted, and a body is whole.
func TestSeriesMoveWhileABodyIsRead(t *testing.T) {
	r := NewRegistry()
	requests := r.Counters("capsa_http_requests_total", "The HTTP requests.", Label{Name: "route", Values: []string{"/healthz"}})
	series := requests.With("/healthz")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 1000 {
				series.Inc()
			}
		})
	}
	for range 10 {
		parseBody(t, string(r.Body()))
	}
	wg.Wait()
	samples, _, _ := parseBody(t, string(r.Body()))
	assert.Equal(t, 4000.0, samples[`capsa_http_requests_total{route="/healthz"}`].value)
}
