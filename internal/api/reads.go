package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// readsListView is one page of a base's reads as the route answers it: the bundle, the side the rows are by — the
// screen's filter, read back — and the rows of that side alone: the callers that read the base's documents, or the
// documents with the count of their readers; next_cursor where the next page starts, absent on the last.
// Identifiers and numbers alone; a content is never here.
type readsListView struct {
	Bundle     string                  `json:"bundle"`
	By         string                  `json:"by"`
	Readers    []store.JournalReadsRow `json:"readers,omitempty"`
	Documents  any                     `json:"documents,omitempty"`
	NextCursor string                  `json:"next_cursor,omitempty"`
}

// readDocumentRow is one document of the page by documents — the listing's page: the concept as a listing answers
// it, with its own reads, and the count of its readers. The page of one caller's documents answers the journal's
// rows instead — a path, its reads and the latest — under the same key: the page is flipped, and its rows are
// documents.
type readDocumentRow struct {
	conceptRow
	Readers int64 `json:"readers"`
}

// readsCursor is the route's opaque cursor: the page's side and its narrowing, and where the page stopped — the
// listing's own cursor under the documents' side, the journal's under every other page.
type readsCursor struct {
	By      string                    `json:"by"`
	Token   string                    `json:"token,omitempty"`
	Path    string                    `json:"path,omitempty"`
	Listing *conceptReadsCursor       `json:"listing,omitempty"`
	Journal *store.JournalReadsCursor `json:"journal,omitempty"`
}

// bundleReads answers one page of a base's reads — who read what, by caller (by=token) or by document
// (by=document, when by is absent): the callers that read the base's documents with the count of the documents
// and the latest read, or the listing by reads with each document's readers. token narrows the callers' page to
// one caller's documents and path the documents' page to one document's readers. A side that is neither, a path
// outside the path's grammar and a cursor this route did not make are refused before anything is read. The
// token's restriction holds as on every read: a bundle it was not given answers as an unknown one.
func (h *Handler) bundleReads(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	slug, by := r.PathValue("slug"), q.Get("by")
	if by == "" {
		by = store.ReadsByDocument
	}
	ask := service.ReadsQuery{By: by, TokenID: q.Get("token"), Path: q.Get("path"), Limit: httpx.QueryInt(r, "limit", 0)}
	var after *readsCursor
	if raw := q.Get("cursor"); raw != "" {
		b, err := base64.RawURLEncoding.DecodeString(raw)
		var c readsCursor
		if err != nil || json.Unmarshal(b, &c) != nil {
			respond(w, nil, fmt.Errorf("%w: the cursor is not one this route made; start again without it", service.ErrInvalidSort))
			return
		}
		after = &c
	}
	if by == store.ReadsByDocument && ask.Path == "" {
		listing, err := service.ReadQueryOf(q.Get("prefix"), q.Get("sort"), q.Get("order"), q.Get("unopened") == "true", q.Get("unshown") == "true", false, nil)
		if err != nil {
			respond(w, nil, err)
			return
		}
		if after != nil {
			// The listing's cursor is judged by the listing's own rule: one of another listing is refused.
			if after.By != by || after.Token != "" || after.Path != "" || after.Listing == nil {
				respond(w, nil, fmt.Errorf("%w: the cursor belongs to another page; start again without it", service.ErrInvalidSort))
				return
			}
			raw, _ := json.Marshal(*after.Listing)
			ask.After, err = conceptReadsAfter(base64.RawURLEncoding.EncodeToString(raw), listing)
			if err != nil {
				respond(w, nil, err)
				return
			}
		}
		ask.Listing = listing
	} else if after != nil {
		if after.By != by || after.Token != ask.TokenID || after.Path != ask.Path || after.Journal == nil {
			respond(w, nil, fmt.Errorf("%w: the cursor belongs to another page; start again without it", service.ErrInvalidSort))
			return
		}
		ask.Reads = *after.Journal
	}
	page, err := h.svc.ReadsOf(r.Context(), adminToken(r), slug, &ask)
	if err != nil {
		respond(w, nil, err)
		return
	}
	view := readsListView{Bundle: slug, By: page.By}
	if ask.TokenID != "" {
		view.Documents = page.Readers // the page of one caller's documents: the journal's rows, a document each
	}
	if page.By == store.ReadsByDocument && ask.Path == "" {
		rows := make([]readDocumentRow, 0, len(page.Documents))
		for i := range page.Documents {
			reads := page.Documents[i].Reads
			rows = append(rows, readDocumentRow{Readers: page.Documents[i].Readers, conceptRow: conceptRow{ConceptSummary: page.Documents[i].ConceptSummary, Reads: &reads}}) //nolint:modernize // an embedded value cannot stand beside a keyed field: its type stays
		}
		view.Documents = rows
		if page.Next.Path != "" {
			raw, _ := json.Marshal(readsCursor{By: page.By, Listing: &conceptReadsCursor{ReadCursor: page.Next, Prefix: ask.Listing.Prefix,
				Sort: ask.Listing.Sort, Desc: ask.Listing.Desc, Unopened: ask.Listing.Unopened, Unshown: ask.Listing.Unshown}})
			view.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
		}
	} else {
		if ask.TokenID == "" { // the page of the callers, or of one document's readers
			view.Readers = page.Readers
		}
		if page.NextReads.ID != "" {
			raw, _ := json.Marshal(readsCursor{By: page.By, Token: ask.TokenID, Path: ask.Path, Journal: &page.NextReads})
			view.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
		}
	}
	respond(w, view, nil)
}
