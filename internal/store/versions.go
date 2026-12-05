package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// ListVersions lists the versions of a concept, newest first: the Version
// nodes behind it, each the write that made it — the content as written,
// under its own number, by its own actor. A concept that is not there, or
// was never rewritten, has none.
func (r *Repo) ListVersions(ctx context.Context, conceptID int64) ([]Version, error) {
	q := helix.ReadQuery("list_versions")
	ids := q.ParamArray("ids", []int64{conceptID}, helix.ParamTypeI64())
	q.VarAs("v", helix.G().N(helix.NodeParam(ids.Name)).Out(helixdb.EdgeHasVersion).
		OrderBy("version", helix.OrderDesc).
		ValueMap("version", "content", "content_hash", "actor", "created_at"))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("v"), &out); err != nil {
		return nil, opErr("list versions", err)
	}
	rows, err := Rows(out["v"])
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	versions := make([]Version, len(rows))
	var errs []error
	for i := range rows {
		versions[i] = Version{
			Version: rows[i].Int("version"), Content: rows[i].Str("content"), ContentHash: rows[i].Str("content_hash"),
			Actor: rows[i].Str("actor"), CreatedAt: rows[i].Time("created_at"),
		}
		errs = append(errs, rows[i].Err())
	}
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	return versions, nil
}
