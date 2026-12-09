package service

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// DerivedFromKey is the frontmatter key under which a concept's file names the episodes it was written
// from: a list of episode ids. The import reads it and hands the ids to the store beside the file, so the
// file's citations are stored with the file and an export gives them back unchanged.
const DerivedFromKey = "x-capsa-derived-from"

// derivedFromOf reads the ids in a frontmatter's x-capsa-derived-from, in their order and without
// repeats. A bare value is a list of one (§11.2 rule 2); an entry that is not a positive integer is dropped.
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

// episodeID is the episode an entry of x-capsa-derived-from names — a number, or one written as
// text — and 0 when it names none.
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
