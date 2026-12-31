package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// memory_digest's rows: a page of the feed where each change says how large its difference was and
// quotes its first changed line — one answer where a client would read every concept the feed named.
// The content that crosses is that line alone, cut: the rest is identifiers and counts, as the feed's.

// DigestFirstLineMax is the bytes of a change's first changed line an answer carries: a line is cut
// there, at a rune's edge.
const DigestFirstLineMax = 200

// DigestRow is one change of a digest: the feed's row — the bundle, the path, the kind, the version, the
// instant, the actor (an identifier, never content) — and what the versions say of it. DiffBytes is absent
// where the difference was not measured: a change of a whole bundle, or a concept whose two versions are
// not both kept — a deleted concept's are behind the trash, and the retention prunes the old ones. A
// creation's difference is its whole content. FirstLine is absent where the change has no line to quote.
// Title and Description come from the frontmatter of a creation alone: a new concept's, as its file writes
// them.
type DigestRow struct {
	Bundle      string    `json:"bundle"`
	Path        string    `json:"path,omitempty"`
	Kind        string    `json:"kind"`
	Version     int       `json:"version,omitempty"`
	At          time.Time `json:"at"`
	Actor       string    `json:"actor,omitempty"`
	DiffBytes   *int      `json:"diff_bytes,omitempty"`
	FirstLine   string    `json:"first_line,omitempty"`
	Title       string    `json:"title,omitempty"`
	Description string    `json:"description,omitempty"`
}

// Digest describes a page of the feed: each row with the size of its difference and its first changed
// line. The page is one the feed answered under the token's restriction — the bundle of every row is
// read again under `visible`, as every read is. A version that cannot be read leaves its fields absent;
// an error of the store ends the digest: one answer is whole or refused.
func (s *Service) Digest(ctx context.Context, tok *store.Token, page *ChangePage) ([]DigestRow, error) {
	rows := make([]DigestRow, 0, len(page.Changes))
	for i := range page.Changes {
		c := &page.Changes[i]
		row := DigestRow{Bundle: c.Bundle, Path: c.Path, Kind: c.Kind, Version: c.Version, At: c.At, Actor: c.Actor}
		if c.Path != "" && c.Version >= 1 {
			if err := s.describe(ctx, tok, &row); err != nil {
				return nil, err
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// describe fills a row from the two versions of its concept: the one the change made and the one before
// it, read in the store of the concept's base. A bundle the token may not read answers ErrNoBundle, as on
// every read; a concept or a version that is not there leaves the row as the feed's.
func (s *Service) describe(ctx context.Context, tok *store.Token, row *DigestRow) error {
	b, err := s.bundle(ctx, row.Bundle)
	if err != nil {
		if errors.Is(err, ErrNoBundle) {
			return nil // a deleted bundle: its rows stay the feed's
		}
		return err
	}
	if err := visible(tok, b); err != nil {
		return err
	}
	st, err := s.storeOf(ctx, b)
	if err != nil {
		return err
	}
	c, err := st.GetConceptOf(ctx, b, NormalizePath(row.Path))
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("digest: %w", err)
	}
	cur, err := st.GetVersion(ctx, c.ID, row.Version)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("digest: %w", err)
	}
	before := ""
	if row.Version > 1 {
		prev, err := st.GetVersion(ctx, c.ID, row.Version-1)
		if errors.Is(err, store.ErrNotFound) {
			return nil // both are kept, or the difference is not measured
		}
		if err != nil {
			return fmt.Errorf("digest: %w", err)
		}
		before = prev.Content
	}
	size, first := diffOf(before, cur.Content, row.Version == 1)
	row.DiffBytes, row.FirstLine = &size, cutDigestLine(first, DigestFirstLineMax)
	if row.Version == 1 {
		if concept, err := okf.ParseConcept(row.Path, "", []byte(cur.Content)); err == nil {
			row.Title, row.Description = concept.Title, concept.Description
		}
	}
	return nil
}

// cutDigestLine is a line cut to max bytes at a rune's edge; blank is "".
func cutDigestLine(line string, bound int) string {
	line = strings.TrimSpace(line)
	if len(line) <= bound {
		return line
	}
	cut := line[:bound]
	for !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

// diffOf measures the difference between two texts, line by line: the bytes of every line the new text
// adds and of every line it drops — a replaced line counts twice — and the first changed line. An edit's
// first changed line is the first the difference touches that says something: blank lines and the
// frontmatter's delimiters are passed over, a changed line of the frontmatter is quoted like any other. A
// creation's is the first line of its body: its whole file is the difference, and the frontmatter is
// quoted by its title and description.
func diffOf(before, after string, creation bool) (bytes int, first string) {
	oldLines, newLines := fileLines(before), fileLines(after)
	if creation {
		return len(after), digestFirst(fileBody(newLines))
	}
	p := 0
	for p < len(oldLines) && p < len(newLines) && oldLines[p] == newLines[p] {
		p++
	}
	o, n := len(oldLines), len(newLines)
	for o > p && n > p && oldLines[o-1] == newLines[n-1] {
		o, n = o-1, n-1
	}
	oldMid, newMid := oldLines[p:o], newLines[p:n]
	if len(oldMid) == 0 && len(newMid) == 0 {
		return 0, ""
	}
	var added, dropped []int
	if (len(oldMid)+1)*(len(newMid)+1) > diffCellsMax {
		// Too large a pair to align: every line of both middles is the difference.
		for i := range oldMid {
			dropped = append(dropped, i)
		}
		for i := range newMid {
			added = append(added, i)
		}
	} else {
		added, dropped = lcsChanges(oldMid, newMid)
	}
	for _, i := range added {
		bytes += len(newMid[i]) + 1 // the line and its newline
	}
	for _, i := range dropped {
		bytes += len(oldMid[i]) + 1
	}
	// Walk by position: the lowest index among both lists, ties to the new text.
	// Walk by position: the lowest index among both lists, ties to the new text.
	ai, di := 0, 0
	for ai < len(added) || di < len(dropped) {
		takeNew := di >= len(dropped) || (ai < len(added) && added[ai] <= dropped[di])
		if takeNew {
			if line := spoken(newMid[added[ai]]); line != "" {
				return bytes, line
			}
			ai++
		} else {
			if line := spoken(oldMid[dropped[di]]); line != "" {
				return bytes, line
			}
			di++
		}
	}
	return bytes, ""
}

// diffCellsMax is the cells of the alignment table a difference is computed in: above it the middles are
// counted whole. A million cells is four megabytes of int32, for one change.
const diffCellsMax = 1 << 20

// lcsChanges aligns two sequences of lines by their longest common subsequence and answers the lines the
// new text adds and the old one drops, each by its index.
func lcsChanges(oldMid, newMid []string) (added, dropped []int) {
	n, m := len(oldMid), len(newMid)
	table := make([]int32, (n+1)*(m+1))
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if oldMid[i] == newMid[j] {
				table[i*(m+1)+j] = table[(i+1)*(m+1)+j+1] + 1
			} else {
				table[i*(m+1)+j] = max(table[(i+1)*(m+1)+j], table[i*(m+1)+j+1])
			}
		}
	}
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case oldMid[i] == newMid[j]:
			i, j = i+1, j+1
		case table[(i+1)*(m+1)+j] >= table[i*(m+1)+j+1]:
			dropped = append(dropped, i)
			i++
		default:
			added = append(added, j)
			j++
		}
	}
	for ; i < n; i++ {
		dropped = append(dropped, i)
	}
	for ; j < m; j++ {
		added = append(added, j)
	}
	return added, dropped
}

// fileLines splits a text as it was written, its line endings off: a file written with CRLF reads as one
// with LF.
func fileLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

// fileBody is a file's lines under its frontmatter: an empty list when the file holds the frontmatter alone.
func fileBody(all []string) []string {
	if len(all) > 0 && all[0] == "---" {
		for i := 1; i < len(all); i++ {
			if all[i] == "---" {
				return all[i+1:]
			}
		}
	}
	return all
}

// digestFirst is the first line that says something; "" when none does.
func digestFirst(ls []string) string {
	for _, l := range ls {
		if q := spoken(l); q != "" {
			return q
		}
	}
	return ""
}

// spoken is a line as it is quoted: trimmed, and "" for a blank line or a frontmatter delimiter.
func spoken(line string) string {
	line = strings.TrimSpace(line)
	if line == "---" {
		return ""
	}
	return line
}
