package store

import (
	"context"
	"encoding/json"
	"fmt"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// ChunkTextsOf returns the text of every chunk of the concepts named by
// their keys (a bundle's slug and a path), keyed by the concept's path. A
// concept that is not there, or has no chunk, gets no entry. Content
// crosses to the service for a comparison it makes itself; nothing of it is
// logged.
func (r *Repo) ChunkTextsOf(ctx context.Context, keys []string) (map[string][]string, error) {
	out := map[string][]string{}
	if len(keys) == 0 {
		return out, nil
	}
	q := helix.ReadQuery("chunk_texts")
	q.VarAs("texts", helix.G().
		NWithLabelWhere(helixdb.LabelConcept, helix.SourceIsIn(propKey, q.ParamArray("_keys", keys, helix.ParamTypeString()))).
		Bind("c").Out(helixdb.EdgeHasChunk).
		ProjectBindings(
			helix.ProjectNamedBinding("c", propPath, propPath),
			helix.ProjectCurrentBinding(propText, propText),
		))
	var raw map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("texts"), &raw); err != nil {
		return nil, opErr("chunk texts", err)
	}
	rows, err := Rows(raw["texts"])
	if err != nil {
		return nil, fmt.Errorf("chunk texts: %w", err)
	}
	for i := range rows {
		if err := rows[i].Err(); err != nil {
			return nil, fmt.Errorf("chunk texts: %w", err)
		}
		out[rows[i].Str(propPath)] = append(out[rows[i].Str(propPath)], rows[i].Str(propText))
	}
	return out, nil
}
