// Package metrics holds the counts of one process and writes them as Prometheus reads them: the text format
// (version 0.0.4), written by hand — no client library. A series is declared with the fixed set of values each of
// its labels takes, and a series of a value no label declared is refused: nothing a request carries — a slug, a
// login, a token, a query, a path — can stand in a body. A count is a number and a name.
package metrics

import (
	"bytes"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// ContentType is what a scrape is answered with: the text format and its version.
const ContentType = "text/plain; version=0.0.4"

// MaxBody bounds the body of a scrape. The counts move nothing in it; what grows it is the series that were
// moved, and each family is bounded by the sets of its labels. Should a body outgrow it, the series are written
// whole, one line each, until it is reached — the process's own stand first — and the rest is left out.
const MaxBody = 1 << 20

// The three types a family has.
const (
	kindCounter   = "counter"
	kindGauge     = "gauge"
	kindHistogram = "histogram"
)

// undeclaredName counts the series asked of a value no label declares: a mistake of the code, and the one number
// that says it happened.
const undeclaredName = "capsa_metrics_undeclared_total"

// Registry holds the series of one process, in the order they were declared.
type Registry struct {
	mu         sync.Mutex
	families   []*family
	undeclared atomic.Int64
}

var (
	defaultOnce sync.Once
	defaultReg  *Registry
)

// Default is the registry of the process, made at its first ask. A test builds its own with NewRegistry.
func Default() *Registry {
	defaultOnce.Do(func() { defaultReg = NewRegistry() })
	return defaultReg
}

// NewRegistry makes a registry with the process's own three series first: the goroutines, the resident memory
// and the CPU seconds.
func NewRegistry() *Registry {
	r := &Registry{}
	r.Gauge("capsa_go_goroutines", "Number of goroutines that currently exist.", func() float64 {
		return float64(runtime.NumGoroutine())
	})
	r.Gauge("capsa_process_resident_memory_bytes", "Resident memory of the process in bytes: now where the OS keeps that number (Linux), else the most it ever held.", func() float64 {
		_, resident := processUsage()
		return resident
	})
	// A counter by what the OS counted so far: read at the scrape, for it is the OS that keeps it.
	r.read("capsa_process_cpu_seconds_total", "Total user and system CPU time spent in seconds.", kindCounter, func() float64 {
		cpu, _ := processUsage()
		return cpu
	})
	// Fourth, so that it stands in every body: what was refused since the process began.
	r.read(undeclaredName, "The series asked of a label value that no label declares: a mistake of the code.", kindCounter, func() float64 {
		return float64(r.undeclared.Load())
	})
	return r
}

// Label names one label of a family and every value it takes: a fixed set, written in the code — a route's
// pattern, a tool's name, a status class — never a value of a request.
type Label struct {
	Name   string
	Values []string
}

// family is one metric: its type, its labels and the series that were moved.
type family struct {
	kind     string
	name     string
	help     string
	labels   []Label
	bounds   []float64 // a histogram's upper bounds, ascending
	read     func() float64
	children map[string]*child
}

// child is one series of a family: its label values and what it counts.
type child struct {
	values []string
	count  Counter
	hist   *Histogram
}

// Counter is one series of a count. A nil Counter is a series nobody declared: it counts nothing.
type Counter struct {
	v atomic.Int64
}

// Inc moves the counter by one.
func (c *Counter) Inc() {
	if c != nil {
		c.v.Add(1)
	}
}

// Add moves the counter by n; nothing moves when n is not positive.
func (c *Counter) Add(n int64) {
	if c != nil && n > 0 {
		c.v.Add(n)
	}
}

// Value is what the counter holds.
func (c *Counter) Value() int64 {
	if c == nil {
		return 0
	}
	return c.v.Load()
}

// Counters is a family of counters over fixed labels.
type Counters struct {
	r *Registry
	f *family
}

// Counters declares a family of counters: its name, its help and its labels. A name declared again is the family
// that stands when the shape is the same — its labels take the union of the values — and stops the process when
// it is not: a mistake of the code, found at a start.
func (r *Registry) Counters(name, help string, labels ...Label) *Counters {
	return &Counters{r: r, f: r.declare(&family{kind: kindCounter, name: name, help: help, labels: labels})}
}

// With is the series of these label values, in the order of the labels: zero until it is moved. A value no label
// declares, or a wrong number of them, answers nil — nothing of it reaches a body.
func (c *Counters) With(values ...string) *Counter {
	ch := c.r.series(c.f, values)
	if ch == nil {
		return nil
	}
	return &ch.count
}

// Histograms is a family of histograms over fixed labels and fixed buckets.
type Histograms struct {
	r *Registry
	f *family
}

// Histograms declares a family of histograms: bounds are the upper bounds of its buckets, ascending.
func (r *Registry) Histograms(name, help string, bounds []float64, labels ...Label) *Histograms {
	return &Histograms{r: r, f: r.declare(&family{kind: kindHistogram, name: name, help: help, labels: labels, bounds: bounds})}
}

// With is the series of these label values, in the order of the labels; nil when a value is not declared.
func (h *Histograms) With(values ...string) *Histogram {
	ch := h.r.series(h.f, values)
	if ch == nil {
		return nil
	}
	return ch.hist
}

// Histogram is one series of a histogram family: its buckets, their sum and their count. A nil Histogram observes
// nothing.
type Histogram struct {
	mu      sync.Mutex
	bounds  []float64
	buckets []int64
	sum     float64
	count   int64
}

// Observe records one value, in the unit of the family.
func (h *Histogram) Observe(v float64) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sum += v
	h.count++
	for i, upper := range h.bounds {
		if v <= upper {
			h.buckets[i]++
		}
	}
}

// seen is what the series saw, read as one.
func (h *Histogram) seen() (buckets []int64, sum float64, count int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.buckets), h.sum, h.count
}

// Gauge declares a series with no labels whose value is read at every scrape. It is read outside the registry's
// lock, so that a gauge may count what else the registry holds.
func (r *Registry) Gauge(name, help string, read func() float64) {
	r.read(name, help, kindGauge, read)
}

// read declares a series with no labels whose value is read at every scrape.
func (r *Registry) read(name, help, kind string, read func() float64) {
	r.declare(&family{kind: kind, name: name, help: help, read: read})
}

// declare adds a family, or answers the one of its name when its shape is the same.
func (r *Registry) declare(f *family) *family {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, known := range r.families {
		if known.name != f.name {
			continue
		}
		if !known.sameShape(f) {
			panic("metrics: " + f.name + " is declared again with another shape")
		}
		known.take(f)
		return known
	}
	f.children = make(map[string]*child)
	r.families = append(r.families, f)
	return f
}

// sameShape tells whether two families of one name are one metric: the type, the names of the labels and the
// buckets.
func (f *family) sameShape(o *family) bool {
	if f.kind != o.kind || len(f.labels) != len(o.labels) || !slices.Equal(f.bounds, o.bounds) {
		return false
	}
	for i := range f.labels {
		if f.labels[i].Name != o.labels[i].Name {
			return false
		}
	}
	return true
}

// take grows the labels of a family by the values of another of its shape.
func (f *family) take(o *family) {
	for i := range f.labels {
		for _, v := range o.labels[i].Values {
			if !slices.Contains(f.labels[i].Values, v) {
				f.labels[i].Values = append(f.labels[i].Values, v)
			}
		}
	}
}

// series is the child of a family under these label values, made at its first ask. A value no label declares is
// refused: nil, and the registry counts one.
func (r *Registry) series(f *family, values []string) *child {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(values) != len(f.labels) {
		r.undeclared.Add(1)
		return nil
	}
	for i, v := range values {
		if !slices.Contains(f.labels[i].Values, v) {
			r.undeclared.Add(1)
			return nil
		}
	}
	key := strings.Join(values, "\x00")
	ch := f.children[key]
	if ch == nil {
		ch = &child{values: slices.Clone(values)}
		if f.kind == kindHistogram {
			ch.hist = &Histogram{bounds: f.bounds, buckets: make([]int64, len(f.bounds))}
		}
		f.children[key] = ch
	}
	return ch
}

// snapshot is a family as a scrape reads it: its label sets and its series copied, so that a family declared or
// moved meanwhile is neither read half-made nor waited for.
type snapshot struct {
	kind     string
	name     string
	help     string
	labels   []Label
	bounds   []float64
	read     func() float64
	children []*child
}

// copy is the family under the registry's lock.
func (f *family) copy() snapshot {
	s := snapshot{kind: f.kind, name: f.name, help: f.help, labels: make([]Label, len(f.labels)), bounds: f.bounds, read: f.read}
	for i := range f.labels {
		s.labels[i] = Label{Name: f.labels[i].Name, Values: slices.Clone(f.labels[i].Values)}
	}
	for _, ch := range f.children {
		s.children = append(s.children, ch)
	}
	slices.SortFunc(s.children, func(a, b *child) int {
		return strings.Compare(strings.Join(a.values, "\x00"), strings.Join(b.values, "\x00"))
	})
	return s
}

// Handler answers a scrape: the series of the registry in the text format. Any method is answered like GET: the
// route's twin answers the others before.
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		body := r.Body()
		w.Header().Set("Content-Type", ContentType)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	})
}

// Body is what a scrape answers: every family in the order of its declaration — HELP and TYPE, then its series —
// and last the count of the refused series. It is under MaxBody whatever the counts.
func (r *Registry) Body() []byte {
	parts := make([]snapshot, 0, len(r.families))
	r.mu.Lock()
	for _, f := range r.families {
		parts = append(parts, f.copy())
	}
	r.mu.Unlock()
	var out scrape
	for i := range parts {
		parts[i].write(&out)
	}
	return out.Bytes()
}

// scrape is the body of a scrape as it is written: whole lines until MaxBody, then nothing.
type scrape struct {
	bytes.Buffer
	full bool
}

// line writes one line of the format; past the bound it writes nothing more.
func (b *scrape) line(s string) {
	if b.full || b.Len()+len(s) > MaxBody {
		b.full = true
		return
	}
	_, _ = b.WriteString(s)
}

// write is one family as the text format reads it.
func (s *snapshot) write(b *scrape) {
	b.line("# HELP " + s.name + " " + escapeText(s.help) + "\n")
	b.line("# TYPE " + s.name + " " + s.kind + "\n")
	switch {
	case s.read != nil:
		// A value the OS does not give stands as NaN, which the format takes.
		b.line(sample(s.name, nil, nil, "", "", s.read()))
	case s.kind == kindHistogram:
		for _, ch := range s.children {
			s.histogram(b, ch)
		}
	default:
		for _, ch := range s.children {
			b.line(sample(s.name, s.labels, ch.values, "", "", float64(ch.count.Value())))
		}
	}
}

// histogram writes one series of a histogram: its buckets in their order, under +Inf, then the sum and the count.
func (s *snapshot) histogram(b *scrape, ch *child) {
	buckets, sum, count := ch.hist.seen()
	for i, upper := range s.bounds {
		b.line(sample(s.name+"_bucket", s.labels, ch.values, "le", strconv.FormatFloat(upper, 'g', -1, 64), float64(buckets[i])))
	}
	b.line(sample(s.name+"_bucket", s.labels, ch.values, "le", "+Inf", float64(count)))
	b.line(sample(s.name+"_sum", s.labels, ch.values, "", "", sum))
	b.line(sample(s.name+"_count", s.labels, ch.values, "", "", float64(count)))
}

// sample is one line: the name, the labels in their declared order and a label more (a histogram's `le`), and
// the value.
func sample(name string, labels []Label, values []string, extraName, extraValue string, v float64) string {
	var b strings.Builder
	b.WriteString(name)
	open := false
	write := func(n, value string) {
		if open {
			b.WriteByte(',')
		} else {
			b.WriteByte('{')
			open = true
		}
		b.WriteString(n)
		b.WriteString(`="`)
		b.WriteString(escapeValue(value))
		b.WriteByte('"')
	}
	for i := range labels {
		write(labels[i].Name, values[i])
	}
	if extraName != "" {
		write(extraName, extraValue)
	}
	if open {
		b.WriteByte('}')
	}
	b.WriteByte(' ')
	b.WriteString(strconv.FormatFloat(v, 'g', -1, 64))
	b.WriteByte('\n')
	return b.String()
}

// escapeValue is a label's value as the format reads it: the backslash, the quote and the line feed escaped.
func escapeValue(v string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(v)
}

// escapeText is a HELP as the format reads it: the backslash and the line feed escaped.
func escapeText(v string) string {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`).Replace(v)
}
