package mcp

import (
	"context"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// listingFolder names a folder page's cursor in cursor.Listing: the stream memory_get makes of a prefix.
// A cursor of another listing — memory_list's of the same prefix among them — is refused, not read as
// this one's.
const listingFolder = "folder"

// folderStep is how many paths the listing is asked for at a time: a page of the stream is cut by the
// byte budget alone, and the listing's own pages are walked until the budget is full or the prefix ends.
const folderStep = 100

// folderAfter is the path a folder's page starts after: the one its cursor names when the cursor is this
// prefix's own, the start without a cursor — and a cursor of another listing, another prefix or another
// value of include_deprecated is refused, not ignored.
func folderAfter(in *getInput) (string, *gomcp.CallToolResult) {
	if in.Cursor == "" {
		return "", nil
	}
	c, err := decodeCursor(in.Cursor)
	if err != nil || c.Bundle != in.Bundle || c.Prefix != in.Prefix || c.All != in.IncludeDeprecated || c.Listing != listingFolder || c.Status != "" {
		return "", invalid("memory_get", "the cursor belongs to another listing (another bundle, prefix or include_deprecated); start again without it")
	}
	return c.After, nil
}

// getFolder is the answer to a prefix: the whole files under it in path order, as many as the byte
// budget holds — the stream a folder is read by, a page at a time, under the batch's envelope. An entry
// that fits whole stands whole; the first that does not is cut as a single call cuts it, under the room
// the page leaves, and the page ends after it — a file longer than the budget is read on with path and
// offset, the folder with the cursor. An entry the page cannot hold, cut or not, is left for the page
// that goes on: has_more says so and next_cursor names the last path answered. A concept the listing
// named and the read cannot — deleted between the two statements — stands in its place with error. A
// page is the listing's: the current concepts alone by default, deprecated concepts and tasks under
// include_deprecated, a task being a concept and answered as any other. The openings are counted as a
// list's are: for the entries that stand, when the page is final.
func (s *Server) getFolder(ctx context.Context, tok *store.Token, in *getInput) (getOutput, *gomcp.CallToolResult) {
	after, res := folderAfter(in)
	if res != nil {
		return getOutput{}, res
	}
	kept := []documentOutput{}
	var standing []standingRead
	// last is the path the page ends after — the cursor's place; more says concepts stand after it; stuck
	// is the first the page could not hold.
	last, stuck := after, ""
	var more bool
loop:
	for {
		page, err := s.svc.ListConceptsPage(ctx, tok, in.Bundle, in.Prefix, last, nil, folderStep, in.IncludeDeprecated)
		if err != nil {
			return getOutput{}, fail("memory_get", err)
		}
		more = page.NextCursor != "" || len(page.Concepts) > 0
		for i := range page.Concepts {
			row := &page.Concepts[i]
			more = i+1 < len(page.Concepts) || page.NextCursor != ""
			one := *in
			one.Prefix, one.Cursor, one.Path, one.Paths, one.Sections, one.Items = "", "", row.Path, nil, nil, nil
			mark := readMark(ctx) // what this read adds to the row's keys is kept for a document the answer holds
			d, res, err := s.readDocument(ctx, tok, &one, true)
			if err != nil && !refusedRead(err) {
				return getOutput{}, fail("memory_get", err)
			}
			if res != nil {
				readSince(ctx, mark) // an entry with an error and no document
				entry := documentOutput{Bundle: in.Bundle, Path: row.Path, Error: resText(res)}
				if s.fits(folderAnswer(in, kept, &entry, row.Path, more)) {
					kept, last = append(kept, entry), row.Path
					continue
				}
				stuck, more = row.Path, true // the entry itself stands after the page's end
				break loop
			}
			s.measureRead(ctx, in, d)
			whole := answer(s, s.opts.MaxResultBytes, d)
			entry := newDocument(&whole)
			if !s.fits(folderAnswer(in, kept, &entry, row.Path, more)) {
				// Cut as one call cuts it, under what the page leaves beside its own keys; a cut that holds
				// nothing is not a page's.
				held := false
				if room := s.opts.MaxResultBytes - folderRest(in, kept, row.Path, more); room > 0 {
					cut := answer(s, room, d)
					if cutEntry := newDocument(&cut); !emptied(&cut) && s.fits(folderAnswer(in, kept, &cutEntry, row.Path, more)) {
						entry, held = cutEntry, true
					}
				}
				if !held {
					readSince(ctx, mark)
					stuck, more = row.Path, true // the entry itself stands after the page's end
					break loop
				}
			}
			kept, last = append(kept, entry), row.Path
			if !in.Inspect {
				standing = append(standing, standingRead{len(kept) - 1, d})
			}
		}
		if page.NextCursor == "" {
			break
		}
		last = page.NextCursor
	}
	out := folderAnswer(in, kept, nil, last, more)
	if more && len(kept) == 0 {
		return out, invalid("memory_get", "%s/%s does not fit one entry of %d bytes beside a page's keys: read it with path alone, then the folder with the cursor",
			in.Bundle, service.NormalizePath(stuck), s.opts.MaxResultBytes)
	}
	s.countKept(ctx, &out, standing)
	return out, nil
}

// folderAnswer is a page as it would stand: the entries kept, the entry measured at their end, and the
// cursor after the path it names when the folder goes on.
func folderAnswer(in *getInput, kept []documentOutput, entry *documentOutput, after string, more bool) getOutput {
	out := getOutput{Bundle: in.Bundle, Truncated: more, Documents: make([]documentOutput, 0, len(kept)+1)}
	out.Documents = append(out.Documents, kept...)
	if entry != nil {
		out.Documents = append(out.Documents, *entry)
	}
	out.HasMore = more
	if more && after != "" {
		out.NextCursor = encodeCursor(&cursor{Bundle: in.Bundle, Prefix: in.Prefix, All: in.IncludeDeprecated, After: after, Listing: listingFolder})
	}
	return out
}

// folderRest is what a page takes without the entry being measured: its keys — the cursor among them —
// the entries kept, and the byte of the comma the entry will need.
func folderRest(in *getInput, kept []documentOutput, after string, more bool) int {
	return jsonBytes(folderAnswer(in, kept, nil, after, more)) + min(1, len(kept))
}
