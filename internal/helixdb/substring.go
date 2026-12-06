package helixdb

import (
	"context"

	helix "github.com/helixdb/helix-db/sdks/go"
)

// IdxChunkTextSub is the engine's substring index: the trigrams of a chunk's
// `text`, which a literal filter (the grep step) reads as candidates instead
// of scanning the label.
const IdxChunkTextSub = "chunk.text.substr"

// SubstringIndex is that index's definition. It is deliberately not among
// Indexes: the product builds none at its start — the first substring index
// moves the storage format to version 9, one way (docs/helixdb.md §6) — and
// no search of the product reads it. A measurement's arm builds it on a
// server of its own (EnsureSubstring, store.SearchGrep); a default, a tool
// and the word search stay as they were.
func SubstringIndex() Index {
	return Index{Name: IdxChunkTextSub, Spec: helix.NodeSubstringIndex(LabelChunk, "text")}
}

// EnsureSubstring creates the substring index when it is not there and waits
// for its build, as Ensure does for the graph's own.
func (c *Client) EnsureSubstring(ctx context.Context) error {
	_, err := c.ensureIndex(ctx, SubstringIndex())
	return err
}
