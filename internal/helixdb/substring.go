package helixdb

import (
	"context"

	helix "github.com/helixdb/helix-db/sdks/go"
)

// IdxChunkTextSub is the engine's substring index: the trigrams of a
// chunk's text, which a literal filter reads as candidates instead of
// scanning the label.
const IdxChunkTextSub = "chunk.text.substr"

// SubstringIndex is that index's definition. It is not among Indexes: the first
// substring index moves the storage format to version 9, one way
// (docs/helixdb.md §6), so nothing at start builds it.
func SubstringIndex() Index {
	return Index{Name: IdxChunkTextSub, Spec: helix.NodeSubstringIndex(LabelChunk, "text")}
}

// EnsureSubstring builds the substring index when it is missing and waits for its
// build, as Ensure does for the graph's own.
func (c *Client) EnsureSubstring(ctx context.Context) error {
	_, err := c.ensureIndex(ctx, SubstringIndex())
	return err
}
