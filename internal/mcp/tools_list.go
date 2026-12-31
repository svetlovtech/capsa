package mcp

import (
	"context"
	"slices"
	"time"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

type listInput struct {
	Bundle            string `json:"bundle"`
	Prefix            string `json:"prefix"`
	IncludeDeprecated bool   `json:"include_deprecated"`
	Limit             int    `json:"limit"`
	Cursor            string `json:"cursor"`
	// Where keeps the concepts whose frontmatter carries every named key with the value as its
	// scalar text; absent is no filter.
	Where map[string]string `json:"where"`
	// Fields projects each row to the named keys; empty is every key, or
	// the slim five on a long default page (slimAbove).
	Fields []string `json:"fields"`
	// Sort orders the page: the path, or a figure of the concepts' reads — the four lists an agent
	// curates by. Order is the way, asc or desc. Unopened and Unshown keep the concepts never read
	// directly and never in a search's answer. A listing by reads answers each row's.
	Sort     string `json:"sort"`
	Order    string `json:"order"`
	Unopened bool   `json:"unopened"`
	Unshown  bool   `json:"unshown"`
}

type listOutput struct {
	Concepts   []rowView `json:"concepts"`
	NextCursor string    `json:"next_cursor,omitempty"`
	// Slim says each row carries path, type, title, status and version alone: the default page's
	// projection when it holds more than slimAbove rows.
	Slim bool `json:"slim,omitempty"`
	// NearPrefixes is the hint of a prefix no path starts with: the folders of the bundle nearest to it,
	// at most three, each with the number of concepts under it — identifiers and counts alone. Absent
	// when the prefix was left out, and when a path starts with it.
	NearPrefixes []store.NearPrefix `json:"near_prefixes,omitempty"`
}

// A whole row was the dearest default answer of the catalog (19.3 KB for 100 rows on 120 short
// notes), and the agents it was measured with read the first page whole, then narrowed. So a
// page called with neither limit nor fields carries slim keys a row above this many rows; a short
// page, and every page asked for by limit or fields, is what it was.
const slimAbove = 50

// slimKeys are a slim row's keys.
var slimKeys = []string{fieldPath, fieldType, fieldTitle, fieldStatus, fieldVersion}

// rowView is a concept of a listing, whole or projected to the keys
// `fields` named — the same view as a search hit — with its reads where the
// listing answers them.
type rowView struct {
	rowBody
	keep map[string]bool
	// next is where the page continues after this row, at the listing's own order.
	next store.ReadCursor
}

// rowBody is a listing row as it is written: the summary, and the reads — a concept's counts of use, zeros
// when it was never read — on the listings by reads and wherever fields names them.
type rowBody struct {
	store.ConceptSummary
	Reads *service.Reads `json:"reads,omitempty"`
	// Bytes is the content's size (ConceptSummary.Bytes), written when fields names it alone — never by a
	// default page, whole or slim.
	Bytes int `json:"bytes,omitempty"`
}

// MarshalJSON is the whole row, or only the keys `fields` named. The size is written when the projection
// names it alone.
func (r rowView) MarshalJSON() ([]byte, error) { //nolint:gocritic // a value receiver: json.Marshal must find it on a value, as the answer holds them
	if !named(r.keep, fieldBytes) {
		r.Bytes = 0
	}
	return project(r.rowBody, rowKeys, r.keep)
}

// fieldReads is a listing row's reads, as fields names them.
const fieldReads = "reads"

// rowKeys are a listing row's keys.
var rowKeys = []string{"bundle_id", fieldPath, fieldType, fieldTitle, "description", fieldStatus, fieldVersion, "updated_at", fieldReads, fieldBytes}

func (s *Server) list(ctx context.Context, _ *gomcp.CallToolRequest, in listInput) (*gomcp.CallToolResult, listOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out listOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	after, res := listAfter(&in)
	if res != nil {
		return res, out, nil
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultListPage
	}
	if res := whereRefused("memory_list", in.Where); res != nil {
		return res, out, nil
	}
	q, res := readQueryOf(&in)
	if res != nil {
		return res, out, nil
	}
	page, err := s.svc.ListConceptsByReads(ctx, tok, in.Bundle, q, after, limit)
	if err != nil {
		return fail("memory_list", err), out, nil
	}
	answer := listPage(s, &in, page)
	// The hint is asked with the prefix the listing read — normalized, as its rows were — and is the answer's last
	// part: fitted after the page, whole from the end while the answer is over the budget, as the page lost its
	// rows. A folder's name is never cut.
	answer.NearPrefixes = fitRows(s, s.nearPrefixes(ctx, tok, in.Bundle, q.Prefix, len(answer.Concepts) == 0), func(near []store.NearPrefix) any {
		c := *answer
		c.NearPrefixes = near
		return &c
	})
	return nil, *answer, nil
}

// readQueryOf is the listing as the store takes it: memory_list's four inputs — the sort, with the path
// for none given, the way, and the two filters — beside the prefix.
func readQueryOf(in *listInput) (store.ReadQuery, *gomcp.CallToolResult) {
	q, err := service.ReadQueryOf(in.Prefix, in.Sort, in.Order, in.Unopened, in.Unshown, in.IncludeDeprecated, in.Where)
	if err != nil {
		return q, invalid("memory_list", "%v", err)
	}
	return q, nil
}

// byReads says whether the listing's rows carry their reads: one ordered by a figure of them or filtered by
// them — the lists an agent curates by — and one whose fields names reads.
func byReads(q store.ReadQuery, fields []string) bool {
	return q.Sort != store.ReadByPath || q.Unopened || q.Unshown || slices.Contains(fields, fieldReads)
}

// listAfter is where the page starts: after the row its cursor names when the
// cursor is this listing's own, the start of the listing without a cursor —
// and a cursor of another listing is refused, not ignored.
func listAfter(in *listInput) (store.ReadCursor, *gomcp.CallToolResult) {
	q, res := readQueryOf(in)
	if res != nil {
		return store.ReadCursor{}, res
	}
	if in.Cursor == "" {
		return store.ReadCursor{}, nil
	}
	c, err := decodeCursor(in.Cursor)
	// A cursor made before the sort was carried names none: it is the path listing's, then the default
	// and now.
	if err == nil && c.Sort == "" {
		c.Sort = string(store.ReadByPath)
	}
	same := err == nil && c.Bundle == in.Bundle && c.Prefix == in.Prefix && c.Status == "" && c.All == in.IncludeDeprecated && c.Listing == "" &&
		c.Where == whereOf(in.Where) && c.Sort == string(q.Sort) && c.Desc == q.Desc && c.Unopened == q.Unopened && c.Unshown == q.Unshown
	if !same {
		return store.ReadCursor{}, invalid("memory_list", "the cursor belongs to another listing (another bundle, prefix, sort, order, unopened, unshown, include_deprecated or where); start again without it")
	}
	after := store.ReadCursor{Path: c.After, N: c.N}
	if c.At != "" {
		at, err := time.Parse(time.RFC3339Nano, c.At)
		if err != nil {
			return store.ReadCursor{}, invalid("memory_list", "%v", errBadCursor)
		}
		after.At = at
	}
	return after, nil
}

// listPage is the listing's answer for the service's page: each row as the call's fields name them
// — slim when neither limit nor fields came and the page is long, the reads beside the slim five on a
// listing by reads; decided on the service's page, so the answer says it even when the budget cuts rows —
// then cut to the byte budget, the cursor following the last row kept.
func listPage(s *Server, in *listInput, page *service.ReadPage) *listOutput {
	q, _ := readQueryOf(in)
	reads := byReads(q, in.Fields)
	keep := projection(in.Fields)
	slim := in.Limit <= 0 && len(in.Fields) == 0 && len(page.Concepts) > slimAbove
	if slim {
		keep = projection(slimKeys)
		if reads {
			keep[fieldReads] = true
		}
	}
	rows := make([]rowView, 0, len(page.Concepts))
	for i := range page.Concepts {
		body := rowBody{ConceptSummary: page.Concepts[i].ConceptSummary}
		body.Title = titleOf(body.Title, body.Path)
		body.Bytes = page.Concepts[i].Bytes
		r := rowView{rowBody: body, keep: keep, next: page.Concepts[i].Cursor(q.Sort)}
		if reads {
			shown := page.Concepts[i].Reads
			r.Reads = &shown
		}
		rows = append(rows, r)
	}
	// The service pages by the limit; the byte budget may cut the page
	// shorter, and the cursor follows the last row kept.
	pageOf := func(rows []rowView) *listOutput {
		o := listOutput{Concepts: rows, Slim: slim}
		if len(rows) > 0 {
			last := rows[len(rows)-1]
			c := &cursor{Bundle: in.Bundle, Prefix: in.Prefix, All: in.IncludeDeprecated, Where: whereOf(in.Where),
				After: last.Path, Sort: string(q.Sort), Desc: q.Desc, Unopened: q.Unopened, Unshown: q.Unshown, N: last.next.N}
			if !last.next.At.IsZero() {
				c.At = last.next.At.Format(time.RFC3339Nano)
			}
			o.NextCursor = encodeCursor(c)
		}
		return &o
	}
	kept := fitRows(s, rows, func(rows []rowView) any { return pageOf(rows) })
	out := *pageOf(kept)
	if len(kept) == len(rows) && page.Next.Path == "" {
		out.NextCursor = ""
	}
	return &out
}

const defaultListPage = 100
