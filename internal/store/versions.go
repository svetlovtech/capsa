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

// ListVersions lists the versions of a concept, newest first: each the write
// that made it, its content as written. A concept never rewritten has none.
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
// write's number, who made it, when, and how large — GetVersion opens one.
type VersionSummary struct {
	Version     int       `json:"version"`
	Actor       string    `json:"actor"`
	CreatedAt   time.Time `json:"created_at"`
	Size        int       `json:"size"`
	ContentHash string    `json:"content_hash"`
}

// ListVersionsPage lists a concept's versions, newest first, below before
// (0: from the newest) — at most limit, every one when limit is 0. One
// native read with one bound; only the content's size crosses to capsa.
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

// GetVersion returns one version of a concept, n, as it was written. A
// concept that is not there, or a version it never had, is ErrNotFound.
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

// ImportBase is what a concept's versions say of the imports: whether its
// newest version is one, and the content the newest of them stored.
type ImportBase struct {
	// Versions is how many versions the concept has; zero: none is recorded.
	Versions int
	// NewestImported is true when the newest version was written by an import.
	NewestImported bool
	// ImportHash is the content hash of the newest version an import wrote;
	// "" when none did.
	ImportHash string
}

// importActors are the actors an import's version carries when no mark was
// kept: a version written by an older capsa is known by its actor alone.
var importActors = map[string]bool{"cli": true, "cli:init": true}

// ImportBases answers the ImportBase of each concept named, in one request:
// every version's number, content hash, actor and mark. A concept that is
// not there, or has no version, answers the zero value. No ids: an empty
// answer and no request.
func (r *Repo) ImportBases(ctx context.Context, conceptIDs []int64) (map[int64]ImportBase, error) {
	bases := make(map[int64]ImportBase, len(conceptIDs))
	for _, id := range conceptIDs {
		bases[id] = ImportBase{}
	}
	if len(conceptIDs) == 0 {
		return bases, nil
	}
	q := helix.ReadQuery("import_bases")
	ids := q.ParamArray("ids", conceptIDs, helix.ParamTypeI64())
	// A version's row carries its own id; the edges say whose it is.
	q.VarAs("edges", helix.G().N(helix.NodeParam(ids.Name)).OutE(helixdb.EdgeHasVersion).ValueMap("$from", "$to"))
	q.VarAs("versions", helix.G().N(helix.NodeParam(ids.Name)).Out(helixdb.EdgeHasVersion).
		ValueMap(propID, propVersion, "content_hash", "actor", propImported))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("edges", "versions"), &out); err != nil {
		return nil, opErr("import bases", err)
	}
	edges, err := Rows(out["edges"])
	if err != nil {
		return nil, fmt.Errorf("import bases: %w", err)
	}
	owner := make(map[int64]int64, len(edges))
	for i := range edges {
		from, to := edges[i].Int64("$from"), edges[i].Int64("$to")
		if err := edges[i].Err(); err != nil {
			return nil, fmt.Errorf("import bases: %w", err)
		}
		owner[to] = from
	}
	versions, err := Rows(out["versions"])
	if err != nil {
		return nil, fmt.Errorf("import bases: %w", err)
	}
	// The newest version of each concept, and the newest its imports wrote.
	tallies := make(map[int64]*importTally, len(conceptIDs))
	for i := range versions {
		row := &versions[i]
		id, n, hash := row.ID(), row.Int(propVersion), row.Str("content_hash")
		imported := row.Bool(propImported) || importActors[row.Str("actor")]
		if err := row.Err(); err != nil {
			return nil, fmt.Errorf("import bases: %w", err)
		}
		c, ok := owner[id]
		if !ok {
			continue
		}
		base, tally := bases[c], tallies[c]
		if tally == nil {
			tally = &importTally{}
			tallies[c] = tally
		}
		tally.take(n, imported, hash, &base)
		bases[c] = base
	}
	return bases, nil
}

// StoredConcept is a concept as the bundle's own listing shows it.
type StoredConcept struct {
	ID   int64
	Hash string
}

// StoredHashes answers each concept of the bundle by path with its id and
// the content hash it stores: one read, every row. An unknown bundle has none.
func (r *Repo) StoredHashes(ctx context.Context, bundleID string) (map[string]StoredConcept, error) {
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).Eq("bundle_id", bundleID).Props(propID, propPath, "content_hash"))
	if err != nil {
		return nil, opErr(storedHashesOp, err)
	}
	out := make(map[string]StoredConcept, len(rows))
	for i := range rows {
		if err := rows[i].Err(); err != nil {
			return nil, fmt.Errorf("%s: %w", storedHashesOp, err)
		}
		out[rows[i].Str(propPath)] = StoredConcept{ID: rows[i].ID(), Hash: rows[i].Str("content_hash")}
	}
	return out, nil
}

// storedHashesOp is the operation every error of StoredHashes carries.
const storedHashesOp = "stored hashes"

// importTally follows one concept's versions as they are read: the newest
// of them, and the newest an import wrote.
type importTally struct {
	any, imported int
}

// take counts one version of the concept into its base.
func (t *importTally) take(n int, imported bool, hash string, base *ImportBase) {
	base.Versions++
	if n > t.any {
		t.any, base.NewestImported = n, imported
	}
	if imported && n > t.imported {
		t.imported, base.ImportHash = n, hash
	}
}
