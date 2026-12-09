package service

// The episodes a write was derived from: the x-capsa-derived-from key, its bound, and the merge of a new citation into the file's

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/svetlovtech/capsa/okf"
)

// DerivedFromKey is the frontmatter key that holds the episodes a concept
// was written from: a list of episode ids. An `x-` key, by the convention
// x-capsa-depends-on set (OKF §4.1: a producer names its own keys
// x-<producer>-<name>), and not `sources`: an entry there costs some 170
// bytes an episode in every memory_get against about 15 for an id here.
const DerivedFromKey = "x-capsa-derived-from"

// MaxDerivedFrom is the most episodes one write may cite.
const MaxDerivedFrom = 200

// ErrHumanReviewed marks a write refused because the concept it cites
// episodes onto is human-reviewed. A whole-file put does not restamp
// generated.at, so a verified concept could otherwise change
// under a person's verification and keep its tier.
var ErrHumanReviewed = errors.New("capsa: a human-reviewed concept is not rewritten by a write that cites episodes")

// DerivedFrom cites the episodes a write consolidates. Their ids are merged
// into the file's x-capsa-derived-from as a line edit — the entries the
// file already has stay in order, none is repeated, a CRLF file stays CRLF
// — and the write records them in one request three times: in the file,
// in the CITES edges and in the audit row's `episodes`. Every id must be an
// episode of the write's bundle, whatever its state; a foreign id refuses
// the write (store.ErrNotFound) and nothing is stored. Onto a human-reviewed
// concept the write is refused with ErrHumanReviewed. A later whole-file put
// that drops the key empties the edges: they follow the file.
func DerivedFrom(ids []int64) WriteOption {
	return func(o *writeOptions) {
		if len(ids) == 0 {
			o.derivedFrom = nil
			return
		}
		distinct := slices.Compact(slices.Sorted(slices.Values(slices.Clone(ids))))
		o.derivedFrom = &distinct
	}
}

// ErrInvalidDerivedFrom marks cited episodes that make no sense: an id that is not positive, or too many of them.
var ErrInvalidDerivedFrom = errors.New("capsa: invalid derived_from")

// checkDerivedFrom refuses ids that cannot be an episode's, or too many.
func checkDerivedFrom(ids []int64) error {
	if len(ids) > MaxDerivedFrom {
		return fmt.Errorf("%w: at most %d episodes a write, got %d", ErrInvalidDerivedFrom, MaxDerivedFrom, len(ids))
	}
	for _, id := range ids {
		if id <= 0 {
			return fmt.Errorf("%w: an episode id is 1 or more, got %d", ErrInvalidDerivedFrom, id)
		}
	}
	return nil
}

// withDerivedFrom is the concept of a write read again with the cited
// episodes merged into its file: the merged file is what is stored — one
// version, one content hash.
func withDerivedFrom(p, content string, c *okf.Concept, o writeOptions) (*okf.Concept, error) {
	ids := o.episodes()
	if len(ids) == 0 {
		return c, nil
	}
	if err := checkDerivedFrom(ids); err != nil {
		return nil, err
	}
	merged, err := mergeDerivedFrom(content, ids)
	if err != nil {
		return nil, fmt.Errorf("derived_from: %w", err)
	}
	if merged == content {
		return c, nil
	}
	return parse(p, merged)
}

// mergeDerivedFrom returns the content with the ids added to its
// x-capsa-derived-from: the entries the file has stay first, in their
// order, and each new id follows; none is repeated. A flow list is
// rewritten on its own line, a block list gains item lines after its last
// item, and a missing key gets a line right after `type:`, else at the end
// of the block. Everything else stays byte for byte.
func mergeDerivedFrom(content string, ids []int64) (string, error) {
	existing := derivedFromOfContent(content)
	merged := mergedIDs(existing, ids)
	if len(merged) == len(existing) {
		return content, nil // the file cites them all already
	}
	added := merged[len(existing):] // what the file did not have, in order
	return editFrontmatter(content, func(lines []string, nl string) []string {
		return citeEpisodes(lines, merged, added, nl)
	})
}

// mergedIDs is the ids a file cites once a write adds its own: the ones the
// file had, in their order, and each new one after; none is repeated.
func mergedIDs(existing, ids []int64) []int64 {
	merged := slices.Clone(existing)
	for _, id := range ids {
		if !slices.Contains(merged, id) {
			merged = append(merged, id)
		}
	}
	return merged
}

// citeEpisodes rewrites a frontmatter's x-capsa-derived-from to list ids, of
// which added are new: a block list gains item lines after its last item, a
// flow list is rewritten on its own line with a comment after the list kept,
// and a missing key gets its line right after `type:`, else at the end of the block.
func citeEpisodes(lines []string, ids, added []int64, nl string) []string {
	key := DerivedFromKey + ":"
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, key) })
	if i < 0 {
		return insertKeyLines(lines, []string{key + " [" + idList(ids) + "]"}, nl)
	}
	line := lines[i]
	br := lineBreak(line)
	value := strings.TrimSuffix(line[len(key):], br)
	if strings.TrimSpace(value) == "" && i+1 < len(lines) && indented(lines[i+1]) {
		// A block list: the new ids join as item lines, after its last item.
		return appendCitationItems(lines, i, added, br)
	}
	// A flow list — or a scalar that should have been one: the line is
	// rewritten in place, a comment after the list kept.
	_, comment, _ := strings.CutLast(value, "]")
	lines[i] = key + " [" + idList(ids) + "]" + comment + br
	return lines
}

// appendCitationItems adds ids as item lines to a block x-capsa-derived-from
// list — the indented lines after i — at the list's own indentation, after
// its last item.
func appendCitationItems(lines []string, i int, ids []int64, br string) []string {
	indent := indentation(lines[i+1])
	at := i + 1
	for at < len(lines) && indented(lines[at]) {
		at++
	}
	items := make([]string, 0, len(ids))
	for _, id := range ids {
		items = append(items, indent+"- "+strconv.FormatInt(id, 10)+br)
	}
	return slices.Insert(lines, at, items...)
}

// idList is a list of episode ids as a flow list writes them: "1, 2, 3".
func idList(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ", ")
}

// derivedFromOfContent is derivedFromOf on a concept file.
func derivedFromOfContent(content string) []int64 {
	c, err := okf.ParseConcept("", "", []byte(content))
	if err != nil {
		return nil
	}
	return derivedFromOf(c.Frontmatter)
}

// derivedFromOf reads the ids in a frontmatter's x-capsa-derived-from, in
// their order and without repeats. A bare value is a list of one (§11.2
// rule 2); an entry that is not a positive integer is dropped.
func derivedFromOf(fm map[string]any) []int64 {
	var out []int64
	add := func(v any) {
		if id := episodeID(v); id > 0 && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	switch v := fm[DerivedFromKey].(type) {
	case []any:
		for _, it := range v {
			add(it)
		}
	default:
		add(v)
	}
	return out
}

// episodeID is the episode an entry of x-capsa-derived-from names — a
// number, or one written as text — and 0 when it names none.
func episodeID(v any) int64 {
	var id int64
	switch t := v.(type) {
	case int:
		id = int64(t)
	case int64:
		id = t
	case uint64:
		if t <= math.MaxInt64 {
			id = int64(t)
		}
	case float64:
		id = int64(t)
	case string:
		id, _ = strconv.ParseInt(strings.TrimSpace(t), 10, 64)
	}
	if id <= 0 {
		return 0
	}
	return id
}
