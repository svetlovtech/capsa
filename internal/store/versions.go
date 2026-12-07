package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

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
		OrderBy(propVersion, helix.OrderDesc).
		ValueMap(propVersion, propContent, "content_hash", "actor", propCreatedAt))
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
			Version: rows[i].Int(propVersion), Content: rows[i].Str(propContent), ContentHash: rows[i].Str("content_hash"),
			Actor: rows[i].Str("actor"), CreatedAt: rows[i].Time(propCreatedAt),
		}
		errs = append(errs, rows[i].Err())
	}
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	return versions, nil
}

// VersionSummary is one version of a concept as a listing shows it: the
// write's number, who made it, when, and how large what it wrote is. What
// it wrote is not here — GetVersion opens one version.
type VersionSummary struct {
	Version     int       `json:"version"`
	Actor       string    `json:"actor"`
	CreatedAt   time.Time `json:"created_at"`
	Size        int       `json:"size"`
	ContentHash string    `json:"content_hash"`
}

// ListVersionsPage lists a concept's versions, newest first, below before
// (0: from the newest) — at most limit, every one when limit is 0. One
// native read with one bound, in the order the listing is read. The content
// crosses to capsa to be measured — the engine is asked for nothing but
// what ListVersions asks — and only its size is returned.
func (r *Repo) ListVersionsPage(ctx context.Context, conceptID int64, before, limit int) ([]VersionSummary, error) {
	q := helix.ReadQuery("list_versions_page")
	ids := q.ParamArray("ids", []int64{conceptID}, helix.ParamTypeI64())
	walk := helix.G().N(helix.NodeParam(ids.Name)).Out(helixdb.EdgeHasVersion)
	if before > 0 {
		walk = walk.Where(helix.PredLt(propVersion, q.ParamI64("before", int64(before))))
	}
	walk = walk.OrderBy(propVersion, helix.OrderDesc)
	if limit > 0 {
		walk = walk.Limit(limit)
	}
	q.VarAs("v", walk.ValueMap(propVersion, propContent, "content_hash", "actor", propCreatedAt))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("v"), &out); err != nil {
		return nil, opErr("list versions", err)
	}
	rows, err := Rows(out["v"])
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	versions := make([]VersionSummary, len(rows))
	var errs []error
	for i := range rows {
		versions[i] = VersionSummary{
			Version: rows[i].Int(propVersion), Actor: rows[i].Str("actor"), CreatedAt: rows[i].Time(propCreatedAt),
			Size: len(rows[i].Str(propContent)), ContentHash: rows[i].Str("content_hash"),
		}
		errs = append(errs, rows[i].Err())
	}
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	return versions, nil
}

// GetVersion returns one version of a concept — n — as it was written: the
// content, by its actor, at its time. A concept that is not there, or a
// version it never had, is ErrNotFound.
func (r *Repo) GetVersion(ctx context.Context, conceptID int64, n int) (*Version, error) {
	q := helix.ReadQuery("get_version")
	ids := q.ParamArray("ids", []int64{conceptID}, helix.ParamTypeI64())
	q.VarAs("v", helix.G().N(helix.NodeParam(ids.Name)).Out(helixdb.EdgeHasVersion).
		Where(helix.PredEq(propVersion, q.ParamI64("n", int64(n)))).
		ValueMap(propVersion, propContent, "content_hash", "actor", propCreatedAt))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("v"), &out); err != nil {
		return nil, opErr("get version", err)
	}
	rows, err := Rows(out["v"])
	if err != nil {
		return nil, fmt.Errorf("get version: %w", err)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("%w: version %d", ErrNotFound, n)
	}
	row := rows[0]
	v := &Version{
		Version: row.Int(propVersion), Content: row.Str(propContent), ContentHash: row.Str("content_hash"),
		Actor: row.Str("actor"), CreatedAt: row.Time(propCreatedAt),
	}
	if err := row.Err(); err != nil {
		return nil, fmt.Errorf("get version: %w", err)
	}
	return v, nil
}
