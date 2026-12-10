package store

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/usage"
)

// The four properties of a concept's reads: three figures and the time of the last read of any kind. Each is absent
// until the first read and grows in place; a concept write sets and removes none of them.
const (
	propReadsVector = "reads_vector"
	propReadsWords  = "reads_words"
	propReadsDirect = "reads_direct"
	propReadLastAt  = "read_last_at"
)

// readsProps are the four, as a page of the listing reads them.
var readsProps = []string{propReadsVector, propReadsWords, propReadsDirect, propReadLastAt}

// readsChunk is how many concepts one request grows. A concept is seven steps at the most, and a batch above about
// 1,435 steps exhausts the planner (doc.go, "The size of one request").
const readsChunk = 100

// GrowReads is the meter's read sink: what a flush holds, sent unawaited — readsChunk concepts a request.
func (r *Repo) GrowReads(ctx context.Context, reads []usage.Read) error {
	return r.growInChunks(ctx, reads, Unawaited())
}

// growInChunks adds each read's figures to the properties of its concept's own node and stamps read_last_at with the
// server's clock. The figures of one request are whole or nothing: a conflicting request is sent again (Repo.Send),
// so two writers leave the sum of their reads. A request that fails ends the walk, and the answer names the reads
// it left: the meter holds those again, not the ones a request before grew. A concept that is not there is left
// alone.
//
// The figures record use, not knowledge: the caller sends them unawaited (doc.go, "A sequence of requests" — the
// exception). They grow no counter and write no audit row, so the change feed never shows them.
func (r *Repo) growInChunks(ctx context.Context, reads []usage.Read, opts ...SendOption) error {
	for len(reads) > 0 {
		part := reads
		if len(part) > readsChunk {
			part = reads[:readsChunk]
		}
		if err := r.growReadChunk(ctx, part, opts...); err != nil {
			return &usage.UnwrittenError{Err: err, Reads: reads}
		}
		reads = reads[len(part):]
	}
	return nil
}

// growReadChunk grows the figures of at most readsChunk concepts in ONE request. A part with no figure to grow sends
// nothing: an empty request is one the server refuses.
func (r *Repo) growReadChunk(ctx context.Context, part []usage.Read, opts ...SendOption) error {
	w := newWrite("reads_grow")
	lanes := 0
	for i := range part {
		if part[i].ConceptID <= 0 || part[i].Vector+part[i].Words+part[i].Direct == 0 {
			continue
		}
		lanes++
		n := strconv.Itoa(i)
		w.Bind("c"+n, ByID(w.I64s("ids"+n, []int64{part[i].ConceptID})))
		for _, f := range []struct {
			name, prop string
			n          int64
		}{
			{"v", propReadsVector, part[i].Vector}, {"w", propReadsWords, part[i].Words}, {"d", propReadsDirect, part[i].Direct},
		} {
			if f.n == 0 {
				continue
			}
			// One step a figure: two — set where absent, grow where there — both run for an absent one, the
			// second seeing what the first wrote.
			w.When("g"+f.name+n, "c"+n, Of("c"+n).Limit(1).SetProperty(f.prop, grown(f.prop, float64(f.n))))
		}
		w.When("l"+n, "c"+n, Of("c"+n).Limit(1).SetProperty(propReadLastAt, now()))
	}
	if lanes == 0 {
		return nil
	}
	if _, err := r.Send(ctx, w, opts...); err != nil {
		return fmt.Errorf("concept reads: %w", mapErr(err))
	}
	return nil
}

// grown is a figure after a read: the stored one grown by the read, or the read alone where none is stored — an f64
// from its first value, as the server's add writes it.
func grown(prop string, n float64) helix.Expr {
	set := helix.ExprVal(n)
	return helix.ExprCase([]helix.WhenThen{{When: helix.PredHasKey(prop), Then: helix.ExprProp(prop).Add(helix.ExprVal(n))}}, &set)
}

// Reads is a concept's use as a listing and a view answer it: how many times it stood in an answer of the search by
// meaning (Vector) and by words (Words), how many times it was read directly (Direct), and when it was last read of
// any kind (LastAt: nil until the first read). An absent property reads 0.
type Reads struct {
	Vector int64      `json:"vector"`
	Words  int64      `json:"words"`
	Direct int64      `json:"direct"`
	LastAt *time.Time `json:"read_last_at,omitempty"`
}

// Returned is how many times a search answered the concept: by meaning and by words together.
func (r Reads) Returned() int64 { return r.Vector + r.Words }

// Unread says no search answered the concept and nobody opened it.
func (r Reads) Unread() bool { return r.Vector == 0 && r.Words == 0 && r.Direct == 0 }

// Unopened says a search answered the concept and nobody opened it.
func (r Reads) Unopened() bool { return r.Returned() > 0 && r.Direct == 0 }

// readsOf is a row's four properties, 0 and nil where they are absent.
func readsOf(row *Row) Reads {
	r := Reads{Vector: row.Int64(propReadsVector), Words: row.Int64(propReadsWords), Direct: row.Int64(propReadsDirect)}
	if row.Has(propReadLastAt) {
		r.LastAt = row.TimePtr(propReadLastAt)
	}
	return r
}

// ConceptUse is a listing entry with the concept's reads: what the HTTP listing answers. The tool's listing keeps
// ConceptSummary, which carries none of them.
type ConceptUse struct {
	ConceptSummary
	Reads Reads `json:"reads"`
}

// useProps are the listing's properties beside the four of the reads.
var useProps = append(slices.Clone(summaryProps), readsProps...)

// useListing is the listing of a bundle's concepts with their reads, in key order.
func useListing(includeNotCurrent bool) bundleListing[ConceptUse] {
	return bundleListing[ConceptUse]{
		page: func() *Page {
			p := NewPage(helixdb.LabelConcept)
			if !includeNotCurrent {
				p.In(propStatus, currentStatuses)
			}
			return p.Asc(propKey).Props(useProps...)
		},
		size: listingPage,
		of:   useOf,
	}
}

// useOf is a listing entry as its row carries it.
func useOf(row *Row) (ConceptUse, error) {
	s, err := summaryOf(row)
	if err != nil {
		return ConceptUse{}, err
	}
	return ConceptUse{ConceptSummary: s, Reads: readsOf(row)}, row.Err()
}

// ListConceptUsePage is ListConceptsPage with each row's reads, for the doors that answer them: up to limit concepts of
// the bundle under prefix, in path order, after the cursor.
func (r *Repo) ListConceptUsePage(ctx context.Context, slug, prefix, after string, limit int, includeNotCurrent bool) ([]ConceptUse, error) {
	out, err := useListing(includeNotCurrent).read(ctx, r, slug, prefix, after, limit)
	if err != nil {
		return nil, opErr("list concepts with reads", err)
	}
	return out, nil
}

// UseSort is the figure a listing by use is ordered by.
type UseSort string

const (
	// UseByReads orders by what a search answered: by meaning and by words together.
	UseByReads UseSort = "reads"
	// UseByOpened orders by the direct reads.
	UseByOpened UseSort = "opened"
)

// UseQuery is how a listing by use is asked: the path prefix, the not-current concepts, the figure ordered by and its
// way, and the two filters — Unread (never answered, never opened) and Unopened (answered, never opened).
type UseQuery struct {
	Prefix            string
	IncludeNotCurrent bool
	Sort              UseSort
	// Desc orders the most read first; the ties are by path, either way.
	Desc     bool
	Unread   bool
	Unopened bool
}

// ListConceptsByUse lists every concept of the bundle under prefix with its reads, ordered in the process by the figure
// asked — the most read first, or the least — the ties by path, with the filters of the query. One read with one bound
// and no index: a page of the bundle's concepts with their properties at a time.
func (r *Repo) ListConceptsByUse(ctx context.Context, slug string, q UseQuery) ([]ConceptUse, error) {
	all, err := useListing(q.IncludeNotCurrent).read(ctx, r, slug, q.Prefix, "", 0)
	if err != nil {
		return nil, opErr("list concepts by use", err)
	}
	out := slices.DeleteFunc(all, func(u ConceptUse) bool { return !q.keeps(u.Reads) })
	sort.SliceStable(out, func(i, j int) bool { return q.compare(&out[i], &out[j]) < 0 })
	return out, nil
}

// compare is the order of a listing by use: the figure, the query's way, then the path.
func (q UseQuery) compare(a, b *ConceptUse) int {
	c := cmp.Compare(q.key(a.Reads), q.key(b.Reads))
	if q.Desc {
		c = -c
	}
	if c == 0 {
		c = cmp.Compare(a.Path, b.Path)
	}
	return c
}

// key is the figure the listing is ordered by.
func (q UseQuery) key(r Reads) int64 {
	if q.Sort == UseByOpened {
		return r.Direct
	}
	return r.Returned()
}

// keeps says a concept passes the filters.
func (q UseQuery) keeps(r Reads) bool {
	switch {
	case q.Unread:
		return r.Unread()
	case q.Unopened:
		return r.Unopened()
	}
	return true
}

// ReadCounts counts, among the concepts of the bundle that a search answers by default (draft and stable), those no
// search answered and nobody opened, and those a search answered and nobody opened. One bound: a page of the bundle's
// concepts with the four properties at a time.
func (r *Repo) ReadCounts(ctx context.Context, slug string) (neverReturned, returnedNeverOpened int64, err error) {
	l := bundleListing[Reads]{
		// The key says the walk that it left the bundle and the path is its cursor: a page read without the path
		// is the first one again, and the walk would never end.
		page: func() *Page {
			return NewPage(helixdb.LabelConcept).In(propStatus, currentStatuses).Asc(propKey).Props(append([]string{propKey, propPath}, readsProps...)...)
		},
		size: listingPage,
		of:   func(row *Row) (Reads, error) { return readsOf(row), row.Err() },
	}
	all, err := l.read(ctx, r, slug, "", "", 0)
	if err != nil {
		return 0, 0, opErr("read counts", err)
	}
	for _, r := range all {
		switch {
		case r.Unread():
			neverReturned++
		case r.Unopened():
			returnedNeverOpened++
		}
	}
	return neverReturned, returnedNeverOpened, nil
}
