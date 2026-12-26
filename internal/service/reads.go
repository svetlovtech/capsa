package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// A concept's reads are counts of use, answered to the one who curates: they rank nothing and judge nothing. The
// store keeps the counts; the two derived figures are computed here when they are answered, so nothing stored has to
// change when a reader would weigh them otherwise.

// readWeight is what one show at the first place counts: a show at a lower place counts less.
const readWeight = 1000

// readDecimals is how many decimals the two derived figures are rounded to.
const readDecimals = 3

// Reads is a concept's reads as they are answered: the four counts the store keeps, the time of the last show and of
// the last opening (each absent until it first happens), and two figures computed from the counts. RankWeight is the
// mean place of the shows: one when the concept was always first, a half at the third place. Use weighs a direct read
// like one first place. Use is a key to sort by and never a verdict: every input of it stands in this object.
type Reads struct {
	ShownVector  int64      `json:"shown_vector"`
	ShownWord    int64      `json:"shown_word"`
	ShownW       int64      `json:"shown_w"`
	Opened       int64      `json:"opened"`
	LastShownAt  *time.Time `json:"last_shown_at,omitempty"`
	LastOpenedAt *time.Time `json:"last_opened_at,omitempty"`
	RankWeight   float64    `json:"rank_weight"`
	Use          float64    `json:"use"`
}

// readsOf computes a concept's reads from what the store keeps. A concept that was never read answers zeros and no
// stamp: there is no row to read, and the zero of the store's Reads is what it has.
func readsOf(r store.Reads) Reads {
	out := Reads{ShownVector: r.ShownVector, ShownWord: r.ShownWord, ShownW: r.ShownW, Opened: r.Opened,
		LastShownAt: r.LastShownAt, LastOpenedAt: r.LastOpenedAt}
	if shown := r.ShownVector + r.ShownWord; shown > 0 {
		out.RankWeight = rounded(float64(r.ShownW) / (readWeight * float64(shown)))
	}
	out.Use = rounded(float64(r.Opened) + float64(r.ShownW)/readWeight)
	return out
}

// ReadRow is a concept of a listing by reads: the concept as a listing answers it, with its reads as they are
// answered — zeros and no stamp where it was never read.
type ReadRow struct {
	store.ConceptSummary
	Reads Reads `json:"reads"`
	// kept is the row's reads as the store keeps them: the exact figures a cursor is made from.
	kept store.Reads
}

// Cursor is where a listing ordered by sort continues after this row.
func (r *ReadRow) Cursor(sort store.ReadSort) store.ReadCursor {
	return store.ReadCursorOf(&store.ConceptWithReads{ConceptSummary: r.ConceptSummary, Reads: r.kept}, sort)
}

// ReadPage is one page of a listing by reads. Next is where the next page starts, at the last row of the
// page as the service cut it; the zero value on the last page.
type ReadPage struct {
	Concepts []ReadRow        `json:"concepts"`
	Next     store.ReadCursor `json:"next"`
}

// ErrInvalidSort marks a listing asked to be ordered by what is not one of its orders.
var ErrInvalidSort = errors.New("capsa: unknown sort of a listing")

// knownReadSort says whether sort is one of the listing's, the path alone when none is given.
func knownReadSort(sort store.ReadSort) bool {
	switch sort {
	case "", store.ReadByPath, store.ReadByUse, store.ReadByOpened, store.ReadByShown, store.ReadByLastRead:
		return true
	}
	return false
}

// ReadQueryOf is a listing by reads as the store takes it, from what a door was asked: the prefix, the sort —
// the path when none is given — and its way, asc for the path and the stamp and desc for the three counts
// unless order says one, the two filters, the not-current concepts and the frontmatter's where. An unknown
// sort or order is ErrInvalidSort.
func ReadQueryOf(prefix, sort, order string, unopened, unshown, includeNotCurrent bool, where map[string]string) (store.ReadQuery, error) {
	s := store.ReadSort(sort)
	if !knownReadSort(s) || (order != "" && order != "asc" && order != "desc") {
		return store.ReadQuery{}, ErrInvalidSort
	}
	if s == "" {
		s = store.ReadByPath
	}
	// The way when order is not given: the path and the stamp ascend, the three counts descend.
	desc := order == "desc"
	if order == "" {
		desc = s == store.ReadByUse || s == store.ReadByOpened || s == store.ReadByShown
	}
	return store.ReadQuery{Prefix: NormalizePath(prefix), Sort: s, Desc: desc, Unopened: unopened, Unshown: unshown,
		IncludeNotCurrent: includeNotCurrent, Where: where}, nil
}

// ListConceptsByReads lists up to limit concepts of a bundle under the query's prefix, ordered and filtered as
// it asks — by the path or by a figure of the reads — each with its reads as they are answered, after the
// cursor. limit 0 is DefaultListLimit; anything else is clamped to 1..MaxListLimit. The page is one statement
// of the store: nothing is sorted here. The token's bundle restriction holds as on every read.
func (s *Service) ListConceptsByReads(ctx context.Context, tok *store.Token, slug string, q store.ReadQuery, after store.ReadCursor, limit int) (*ReadPage, error) {
	if !knownReadSort(q.Sort) {
		return nil, ErrInvalidSort
	}
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	switch limit {
	case 0:
		limit = DefaultListLimit
	default:
		limit = min(max(limit, 1), MaxListLimit)
	}
	q.Prefix = NormalizePath(q.Prefix)
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	rows, err := repo.ListConceptsByReads(ctx, b.Slug, q, after, limit+1)
	if err != nil {
		return nil, wrap("list concepts", err)
	}
	more := len(rows) > limit
	if more {
		rows = rows[:limit]
	}
	page := &ReadPage{Concepts: make([]ReadRow, 0, len(rows))}
	for i := range rows {
		page.Concepts = append(page.Concepts, ReadRow{ConceptSummary: shownRow(&rows[i].ConceptSummary), Reads: readsOf(rows[i].Reads), kept: rows[i].Reads})
	}
	if more {
		// One row more than the limit stood: another page follows, from the last row kept.
		page.Next = page.Concepts[len(page.Concepts)-1].Cursor(q.Sort)
	}
	return page, nil
}

// shownWeight is what one show adds to a concept's shown_w: the discount of DCG, readWeight / log2(rank + 1) with the
// rank from 1, to the integer. The first place is 1000, the third 500, the tenth 289. A rank before the first counts
// nothing.
func shownWeight(rank int) int64 {
	if rank < 1 {
		return 0
	}
	return int64(math.Round(readWeight / math.Log2(float64(rank+1))))
}

// readBatch is what one answer grows the concepts of one database by: their deltas and where they grow. One database
// answered — repo: the home's alone, or a base the request names —, and its store was held to this line. Several
// answered — row: the registry's row of the database the hit was read from, never the store, which a later batch may
// have closed —, and the counts grow with that database's store held again (countShown).
type readBatch struct {
	repo   store.ReadCounts
	row    *store.BundleDatabase
	deltas []store.ReadDelta
}

// shownBatches is what one answer grows its concepts by: a concept once, however many of its chunks are in the
// answer, at its first place, by the leg that placed that hit — st is the answer's hits and res the answer as the
// service makes it, one hit for one —, the deltas of one database together, in the answer's order. A concept is its
// base's and its id's: the first concept of two bases are two.
func shownBatches(st *searchState, res *Result) []readBatch {
	var out []readBatch
	at := map[string]int{}
	seen := make(map[conceptKey]struct{}, len(res.Hits))
	for i := range res.Hits {
		h := &st.hits[i]
		c := conceptOf(h)
		if _, twice := seen[c]; twice {
			continue
		}
		seen[c] = struct{}{}
		d := store.ReadDelta{ConceptID: c.concept, ShownW: shownWeight(i + 1)}
		if res.Hits[i].Source == ModeVector {
			d.ShownVector = 1
		} else {
			d.ShownWord = 1
		}
		key, batch := "one", readBatch{repo: st.repo}
		if row, is := st.stores[h.BundleID]; is {
			key, batch = "row:"+row.Database, readBatch{row: row}
		}
		n, is := at[key]
		if !is {
			n = len(out)
			at[key] = n
			out = append(out, batch)
		}
		out[n].deltas = append(out[n].deltas, d)
	}
	return out
}

// countShown grows the reads by the batches of one answer. A batch of one database grows now, in the store the search
// held to this line. A batch of the registry's rows grows with their stores held again, eight at a time, as the
// search asked them: a store the search let go may have been closed since by a later database's.
func (s *Service) countShown(ctx context.Context, batches []readBatch) {
	held := make([]readBatch, 0, maxHeldStores)
	for _, b := range batches {
		if b.row == nil {
			s.countReads(ctx, b.repo, b.deltas)
			continue
		}
		held = append(held, b)
		if len(held) == maxHeldStores {
			s.countHeld(ctx, held)
			held = held[:0]
		}
	}
	s.countHeld(ctx, held)
}

// countHeld grows the batches of the registry's rows with their stores held: a database that cannot be opened loses
// its counts, as one that cannot be held — a count lost is a log line of how many, never an error to the caller.
func (s *Service) countHeld(ctx context.Context, batches []readBatch) {
	if len(batches) == 0 {
		return
	}
	rows := make([]store.BundleDatabase, len(batches))
	lost := 0
	for i := range batches {
		rows[i] = *batches[i].row
		lost += len(batches[i].deltas)
	}
	held, err := s.holdRows(ctx, rows, "search")
	defer held.release()
	if err == nil {
		for i := range held.repos {
			for _, b := range batches {
				if b.row.Database == held.rows[i].Database {
					s.countReads(ctx, held.repos[i], b.deltas)
					lost -= len(b.deltas)
				}
			}
		}
	}
	if lost > 0 {
		s.logger.Warn("capsa: concept reads not counted", "lost", lost)
	}
}

// countReads grows the reads by the deltas, in the lane the query log's row takes: unawaited, its error
// dropped. A failure is one log line of how many deltas were lost — a count, never a text — and never an
// error to the caller: an answer is not lost for a count. The counts are the concept's own: they grow in the
// store the concept was read from (repo).
func (s *Service) countReads(ctx context.Context, repo store.ReadCounts, deltas []store.ReadDelta) {
	if len(deltas) == 0 {
		return
	}
	// The read names its own week: the record of the weeks is written here, by the clock the growth reads.
	if err := repo.GrowReads(ctx, deltas, store.WeekStart(s.now()), store.Unawaited()); err != nil {
		s.logger.Warn("capsa: concept reads not counted", "lost", len(deltas), "error", err)
	}
}

// rounded is a figure to readDecimals: the store keeps integers, and a figure answered with more digits would claim
// a precision the counts do not have.
func rounded(v float64) float64 {
	scale := math.Pow(10, readDecimals)
	return math.Round(v*scale) / scale
}

// ErrInvalidReadsBy marks a page of a base's reads asked by a side that is neither the callers nor the documents,
// or narrowed to a caller and to a document at once.
var ErrInvalidReadsBy = errors.New("capsa: a page of reads is by token or by document, narrowed to one of them at most")

// ReadsQuery is one page of a base's reads as a door was asked for it. By is the side grouped — store.ReadsByToken
// (the callers; empty is the same) or store.ReadsByDocument — and empty means the callers. TokenID narrows the
// callers' page to the documents one caller read, Path the documents' page to the readers of one document: one of
// them at most. Under the documents' side with no Path the page is the listing by reads — Listing, its cursor After
// — each row with the count of its readers from the journal; every other page is the journal's, paged by Reads.
// Limit caps the page at store.JournalReadsLimit; zero is that page.
type ReadsQuery struct {
	By      string
	TokenID string
	Path    string
	Listing store.ReadQuery
	After   store.ReadCursor
	Reads   store.JournalReadsCursor
	Limit   int
}

// ReadDocument is one document of the page by documents: the listing's row — the concept as a listing answers it,
// with its own reads — and the count of its readers: the callers that read it, from the journal.
type ReadDocument struct {
	ReadRow
	Readers int64 `json:"readers"`
}

// ReadsPage is one page of a base's reads: the side it is by, and its rows — the callers, or the documents; the
// one the side leaves out is empty. NextReads is where the journal's next page starts (the zero value on the last
// page), Next the listing's. Identifiers and numbers alone; a content is never here.
type ReadsPage struct {
	By        string                   `json:"by"`
	Readers   []store.JournalReadsRow  `json:"readers,omitempty"`
	Documents []ReadDocument           `json:"documents,omitempty"`
	Next      store.ReadCursor         `json:"next"`
	NextReads store.JournalReadsCursor `json:"-"`
}

// ReadsOf is one page of a base's reads as a screen shows it — who read what, by caller or by document. A read is
// one document an answered call of the journal named: a call the journal screen classes refused or failed read
// nothing, a search's shows name no caller and a write is the change feed's. The callers' page is the
// installation's tokens beside the journal, a token that read nothing of the base last; a document's own figures —
// opened, shown — are the listing's, and its readers the journal's: two reads, in two databases where a base's
// concepts sit in one of their own. The side, the path and the page's bound are refused before anything is read,
// and the token's restriction holds as on every read: a bundle it was not given answers as an unknown one.
func (s *Service) ReadsOf(ctx context.Context, tok *store.Token, slug string, q *ReadsQuery) (*ReadsPage, error) {
	switch q.By {
	case "", store.ReadsByToken:
		q.By = store.ReadsByToken
	case store.ReadsByDocument:
	default:
		return nil, fmt.Errorf("%w: %q", ErrInvalidReadsBy, q.By)
	}
	if q.TokenID != "" && q.Path != "" {
		return nil, fmt.Errorf("%w: a page is narrowed to one caller or to one document", ErrInvalidReadsBy)
	}
	if q.Path != "" {
		if err := ValidatePath(q.Path); err != nil {
			return nil, err
		}
		q.Path = NormalizePath(q.Path)
	}
	if q.Limit <= 0 || q.Limit > store.JournalReadsLimit {
		q.Limit = store.JournalReadsLimit
	}
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	out := &ReadsPage{By: q.By}
	// The documents' page: the listing pages the documents — its own order and cursor — and the journal answers the
	// readers of the page's keys.
	if q.By == store.ReadsByDocument && q.Path == "" {
		listing, err := s.ListConceptsByReads(ctx, tok, slug, q.Listing, q.After, q.Limit)
		if err != nil {
			return nil, err
		}
		keys := make([]string, 0, len(listing.Concepts))
		for i := range listing.Concepts {
			keys = append(keys, b.Slug+"/"+listing.Concepts[i].Path)
		}
		readers, err := s.repo.JournalReads(ctx, store.JournalReadsQuery{By: store.ReadsByDocument, Slug: b.Slug, Keys: keys})
		if err != nil {
			return nil, fmt.Errorf("the readers of %s: %w", slug, err)
		}
		byPath := make(map[string]int64, len(readers.Rows))
		for _, r := range readers.Rows {
			byPath[r.Path] = r.Readers
		}
		out.Documents = make([]ReadDocument, 0, len(listing.Concepts))
		for i := range listing.Concepts {
			out.Documents = append(out.Documents, ReadDocument{ReadRow: listing.Concepts[i], Readers: byPath[keys[i]]})
		}
		out.Next = listing.Next
		return out, nil
	}
	key := "" // the key of the one document asked, under the documents' side; empty narrows nothing
	if q.Path != "" {
		key = b.Slug + "/" + q.Path
	}
	page, err := s.repo.JournalReads(ctx, store.JournalReadsQuery{By: q.By, Slug: b.Slug, TokenID: q.TokenID,
		Path: key, After: q.Reads, Limit: q.Limit})
	if err != nil {
		return nil, fmt.Errorf("the reads of %s: %w", slug, err)
	}
	out.Readers, out.NextReads = page.Rows, page.Next
	return out, nil
}
