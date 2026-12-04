package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// Skill files on HelixDB: the folder of a skill next to its SKILL.md. The
// SKILL.md is the Skill concept; every other file of the folder is a
// SkillFile node behind a HAS_FILE edge from the concept — a path relative
// to the folder, a media type, a size, the content's sha256, the content
// (plaintext, as every value is) and the time it was written.
//
// A skill's files are ONE REQUEST with the skill. WriteOptions.Files carries
// them into the concept write (concepts.go), which decides on its own read
// whether the set differs and takes the files lane (uf): the same set, by
// sha256, writes nothing; a different one replaces every file — the old
// nodes are dropped through the relationship stream of the lane's node,
// never by ids from the read — and writes its audit row before the
// concept's own. Nothing of them is versioned: a files-only change bumps no
// version. PutSkillWithFiles is that write's door for a skill;
// ReplaceSkillFiles is the same replacement for a skill known by its id.
// The lane takes the write's expected version and the lease rule of a
// CHANGED write, as the concept's own answer does: a refused write leaves
// the files alone, and an unchanged skill's files are never refused by a
// lease.
//
// The vocabulary is spelled in the package — skillType is the listings'
// (listings.go), the store has one of each name; okf is where it is defined,
// and TestSkillFileVocabulary keeps the two in step.
const skillFilesAction = "skill.replace_files"

// skillFileProps are what a file's listing carries: no content.
var skillFileProps = []string{"$id", "path", "media_type", "size", "sha256", "created_at"}

// skillFileRowsType is the shape of a row the files' for_each writes a file
// from: the size and the sha256 are the store's, computed from the content.
var skillFileRowsType = helix.ParamTypeObjectFields(map[string]helix.QueryParamType{
	"path": helix.ParamTypeString(), "media_type": helix.ParamTypeString(), "size": helix.ParamTypeI64(),
	"sha256": helix.ParamTypeString(), "content": helix.ParamTypeString(),
})

// skillFileRows reads, in one request, the files that hang under the
// concepts of ids — by the HAS_FILE stream — with the asked properties;
// only the one of filePath when it is named. An unknown id is no row.
func (r *Repo) skillFileRows(ctx context.Context, ids []int64, filePath string, props ...string) ([]Row, error) {
	q := helix.ReadQuery("skill_files")
	id := q.ParamArray("ids", orEmpty(ids), helix.ParamTypeI64())
	t := helix.G().N(helix.NodeParam(id.Name)).Out(helixdb.EdgeHasFile)
	if filePath != "" {
		t = t.Where(helix.PredEq("path", q.ParamString("path", filePath)))
	}
	q.VarAs("files", t.ValueMap(props...))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("files"), &out); err != nil {
		return nil, err
	}
	rows, err := Rows(out["files"])
	if err != nil {
		return nil, fmt.Errorf("the files' answer: %w", err)
	}
	return rows, nil
}

// skillFileOf decodes a file node's listing properties.
func skillFileOf(row *Row) (SkillFileInfo, error) {
	f := SkillFileInfo{
		ID: row.ID(), Path: row.Str("path"), MediaType: row.Str("media_type"),
		Size: row.Int("size"), SHA256: row.Str("sha256"), CreatedAt: row.Time("created_at"),
	}
	return f, row.Err()
}

// ListSkillFiles lists the files of a skill without their content, in path
// order — sorted here: a traversal promises no order. A skill without files
// has an empty list; so has an unknown id.
func (r *Repo) ListSkillFiles(ctx context.Context, conceptID int64) ([]SkillFileInfo, error) {
	const op = "list skill files"
	rows, err := r.skillFileRows(ctx, []int64{conceptID}, "", skillFileProps...)
	if err != nil {
		return nil, opErr(op, err)
	}
	out := make([]SkillFileInfo, 0, len(rows))
	for i := range rows {
		f, err := skillFileOf(&rows[i])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b SkillFileInfo) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

// GetSkillFile returns one file of a skill with its content; ErrNotFound
// when the skill has no file of that path. A file belongs to one skill: the
// same path under another is another file.
func (r *Repo) GetSkillFile(ctx context.Context, conceptID int64, filePath string) (*SkillFile, error) {
	const op = "get skill file"
	rows, err := r.skillFileRows(ctx, []int64{conceptID}, filePath, append(slices.Clone(skillFileProps), "content")...)
	if err != nil {
		return nil, opErr(op, err)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("%s: %w", op, ErrNotFound)
	}
	if len(rows) > 1 {
		return nil, fmt.Errorf("%s: %d files under one path", op, len(rows))
	}
	info, err := skillFileOf(&rows[0])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return &SkillFile{SkillFileInfo: info, ConceptID: conceptID, Content: rows[0].Str("content")}, rows[0].Err()
}

// skillPage is how many of a bundle's skills one page of the export names.
const skillPage = 200

// ListSkillFileContents returns every skill file of the bundle with its
// content, each with the path of its skill: what an export writes back as
// folders. The bundle's Skill concepts come in pages — by the key, cut to
// the bundle — and one request per skill reads its files with the content,
// so no answer is one huge response. In skill path order, then file path.
// An unknown bundle has an empty list.
func (r *Repo) ListSkillFileContents(ctx context.Context, bundleID string) ([]SkillFileContent, error) {
	const op = "list skill file contents"
	slug, err := r.bundleSlug(ctx, bundleID)
	if errors.Is(err, ErrNotFound) {
		return []SkillFileContent{}, nil
	}
	if err != nil {
		return nil, opErr(op, err)
	}
	props := append(slices.Clone(skillFileProps), "content")
	out := []SkillFileContent{}
	after := ""
	for {
		rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).Eq("bundle_id", bundleID).Eq("type", skillType).
			After("key", slug+"/"+after).Asc("key").Limit(skillPage+1).Props("$id", "path"))
		if err != nil {
			return nil, opErr(op, err)
		}
		for i := range rows {
			if err := rows[i].Err(); err != nil {
				return nil, fmt.Errorf("%s: %w", op, err)
			}
			files, err := r.skillFileRows(ctx, []int64{rows[i].ID()}, "", props...)
			if err != nil {
				return nil, opErr(op, err)
			}
			for j := range files {
				info, err := skillFileOf(&files[j])
				if err != nil {
					return nil, fmt.Errorf("%s: %w", op, err)
				}
				f := SkillFileContent{ConceptPath: rows[i].Str("path")}
				f.SkillFileInfo, f.ConceptID, f.Content = info, rows[i].ID(), files[j].Str("content")
				if err := files[j].Err(); err != nil {
					return nil, fmt.Errorf("%s: %w", op, err)
				}
				out = append(out, f)
			}
		}
		if len(rows) <= skillPage {
			break
		}
		after = rows[len(rows)-1].Str("path")
	}
	slices.SortFunc(out, func(a, b SkillFileContent) int {
		if c := strings.Compare(a.ConceptPath, b.ConceptPath); c != 0 {
			return c
		}
		return strings.Compare(a.Path, b.Path)
	})
	return out, nil
}

// filesFit refuses a set of files whose rows alone are above what the write
// sender takes — before anything is sent, not after the write's own reads.
// A small set is cleared by a bound, with no marshal: every byte of a
// string is at most six on the wire. A set that may be over is measured as
// the SDK marshals it (encoding/json, which escapes the same way). A set
// under the limit is the sender's to measure exactly, with the concept's
// own bytes beside it. A skill never splits across requests.
func filesFit(path string, rows []map[string]any) error {
	what := "the files"
	if path != "" {
		what = "the files of " + path
	}
	bound := 0
	for _, row := range rows {
		content, _ := row["content"].(string)
		filePath, _ := row["path"].(string)
		media, _ := row["media_type"].(string)
		bound += 6*(len(content)+len(filePath)+len(media)) + 96
		if bound > maxRequestBytes {
			raw, err := json.Marshal(rows) //nolint:errchkjson // strings and integers
			if err != nil {
				return fmt.Errorf("%s: %w", what, err)
			}
			if len(raw) > maxRequestBytes {
				return fmt.Errorf("%w: %s are %.1f MiB on the wire, at most %d",
					ErrRequestTooLarge, what, float64(len(raw))/(1<<20), maxRequestBytes>>20)
			}
			return nil
		}
	}
	return nil
}

// PutSkillWithFiles stores the skill c with files as the WHOLE set of its
// files, in ONE request with the SKILL.md: UpsertConceptIf with
// WriteOptions.Files. A later call with other files replaces them, an empty
// set removes them, and the same set — by sha256 — writes no file again. A
// files-only change bumps no version. Every condition of o is the concept
// write's: the write and its files land together or not at all.
//
// Refused here, before anything is sent: two files of one path, and a set
// of files too large for one request (ErrRequestTooLarge — the sender
// measures the whole body again).
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (r *Repo) PutSkillWithFiles(ctx context.Context, c *Concept, actor string, files []SkillFileInput, o WriteOptions) (UpsertConceptResult, error) {
	rows, _, err := fileRows(files)
	if err != nil {
		return UpsertConceptResult{}, fmt.Errorf("upsert concept: %w", err)
	}
	if err := filesFit(c.Path, rows); err != nil {
		return UpsertConceptResult{}, err
	}
	o.Files = &SkillFileSet{Files: files}
	return r.UpsertConceptIf(ctx, c, actor, o)
}

// filesEach is the for_each that writes a skill's files from the array
// parameter `file_rows`: a SkillFile node per row, behind a HAS_FILE edge
// from the lane's node — the edge inside the body. An empty array writes
// nothing, and the entries after it still run.
func filesEach(w *writeBatch, lane string) {
	w.Each("file_rows", func(bd *writeBody) {
		bd.Bind("_child", helix.G().N(helix.NodeVar(lane)).AddN(helixdb.LabelSkillFile, helix.Props{
			helix.Prop("path", helix.ExprParam("path")), helix.Prop("media_type", helix.ExprParam("media_type")),
			helix.Prop("size", helix.ExprParam("size")), helix.Prop("sha256", helix.ExprParam("sha256")),
			helix.Prop("content", helix.ExprParam("content")), helix.Prop("created_at", helix.ExprTimestamp()),
		}))
		bd.Bind("_edge", helix.G().N(helix.NodeVar(lane)).AddE(helixdb.EdgeHasFile, helix.NodeVar("_child"), nil))
	})
}

// skillFilesRead is what one read answered for a skill named by its id.
type skillFilesRead struct {
	found          bool
	path, slug, id string // the skill's path, its bundle's slug and uuid
	files          []storedFile
}

// readSkillFiles reads a skill by its id — its path and its bundle — and
// its files' fingerprints, in one snapshot. A skill that is not there is a
// zero read, not an error.
func (r *Repo) readSkillFiles(ctx context.Context, conceptID int64) (rd skillFilesRead, err error) {
	q := helix.ReadQuery("skill_files_read")
	at := func() *helix.Traversal { return helix.G().N(helix.NodeParam("ids")) }
	q.ParamArray("ids", []int64{conceptID}, helix.ParamTypeI64())
	q.VarAs("cn", at().ValueMap("$id", "path", "bundle", "bundle_id"))
	q.VarAs("sf", at().Out(helixdb.EdgeHasFile).ValueMap("path", "sha256"))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("cn", "sf"), &out); err != nil {
		return rd, err
	}
	rows, err := Rows(out["cn"])
	if err != nil {
		return rd, fmt.Errorf("the skill's answer: %w", err)
	}
	if len(rows) > 1 {
		return rd, fmt.Errorf("%d skills under one id", len(rows))
	}
	if len(rows) == 1 {
		rd.found, rd.path, rd.slug, rd.id = true, rows[0].Str("path"), rows[0].Str("bundle"), rows[0].Str("bundle_id")
		if err := rows[0].Err(); err != nil {
			return rd, err
		}
	}
	files, err := Rows(out["sf"])
	if err != nil {
		return rd, fmt.Errorf("the files' answer: %w", err)
	}
	for i := range files {
		rd.files = append(rd.files, storedFile{path: files[i].Str("path"), sha256: files[i].Str("sha256")})
		if err := files[i].Err(); err != nil {
			return rd, err
		}
	}
	return rd, nil
}

// sameFiles reports whether the stored set is the sent one: the same paths,
// each with the sha256 of the new content.
func sameFiles(stored []storedFile, prints []map[string]string) bool {
	if len(stored) != len(prints) {
		return false
	}
	want := make(map[string]string, len(prints))
	for _, pr := range prints {
		want[pr["path"]] = pr["sha256"]
	}
	for _, f := range stored {
		if want[f.path] != f.sha256 {
			return false
		}
	}
	return true
}

// skillFilesDetail is what the audit row of a files write says: the set the
// skill holds afterwards — each file's path and content hash, in path order,
// `[]` for none — and the paths that were removed, sorted. Fingerprints,
// never a byte. The `skillFilesDetail` of the PostgreSQL store, unchanged.
func skillFilesDetail(olds []string, prints []map[string]string) map[string]any {
	kept := make(map[string]bool, len(prints))
	for _, pr := range prints {
		kept[pr["path"]] = true
	}
	var removed []string
	for _, path := range olds {
		if !kept[path] {
			removed = append(removed, path)
		}
	}
	slices.Sort(removed) // a read's order is not the log's
	detail := map[string]any{"changed": true, "files": orEmpty(prints)}
	if len(removed) > 0 {
		detail["removed"] = removed
	}
	return detail
}

// ReplaceSkillFiles stores files as the whole set of the skill's files —
// the skill known by its id — replacing the previous ones: an empty list
// removes them all. The same set, by sha256, writes nothing: no file and no
// row. No version moves: the SKILL.md is not this write's. With an audit
// row, the row — `skill.replace_files`, its detail the fingerprints — is
// the request's last entry, under the lane that wrote the files: a refused
// request writes neither. ErrNotFound for a skill that is not there.
//
// What hangs under the skill goes through the relationship stream of the
// lane's node — the nodes that exist when the request runs — never by ids
// from the read, so a request sent again converges on the set.
func (r *Repo) ReplaceSkillFiles(ctx context.Context, conceptID int64, files []SkillFileInput, audit *SkillFilesAudit) error {
	const op = "replace skill files"
	rows, prints, err := fileRows(files)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if err := filesFit("", rows); err != nil {
		return err // before the read: nothing is sent for a set that cannot fit
	}
	rd, err := r.readSkillFiles(ctx, conceptID)
	if err != nil {
		return opErr(op, err)
	}
	if !rd.found {
		return fmt.Errorf("%s: %w", op, ErrNotFound)
	}
	if sameFiles(rd.files, prints) {
		return nil
	}
	olds := make([]string, 0, len(rd.files))
	for _, f := range rd.files {
		olds = append(olds, f.path)
	}

	w := newWrite("replace_skill_files")
	w.Bind("cn", ByID(w.I64s("ids", []int64{conceptID})))
	w.Rows("file_rows", rows, skillFileRowsType)
	// The lane: the skill the read saw, by its id, still at that path.
	w.When("f", "cn", Of("cn", helix.PredEq("path", w.Str("skill_path", rd.path))))
	w.DropChildren("old_file_nodes", "f", "f", helixdb.EdgeHasFile)
	filesEach(w, "f")
	if audit != nil {
		w.CounterIf("f", helixdb.AuditCounter)
		w.AuditIf("f", AuditRow{TokenID: audit.TokenID, Actor: audit.Actor, Action: skillFilesAction},
			&Bundle{ID: rd.id, Slug: rd.slug}, rd.path, skillFilesDetail(olds, prints))
	}
	ans, err := r.Send(ctx, w)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if !ans.Has("cn") {
		return fmt.Errorf("%s: %w", op, ErrNotFound) // gone between the read and the request
	}
	return nil
}

// DeleteSkillsNotIn removes the Skill concepts of the bundle whose path is
// not among paths — the skills a skills directory no longer holds — and,
// in the same request each, their files, chunks and versions. Returns how
// many concepts went. Only Skill concepts are touched: a Note stays.
//
// Not one transaction, as DeleteConceptsNotIn is not: one read names the
// candidates, then one request deletes each — under the version the read
// saw, with no live lease on it (a skill a LIVE lease sits on is kept,
// whoever holds it), the lease judged inside the request. A skill rewritten
// meanwhile is read again, once, and left alone when it keeps moving. With
// an audit row, each deleted skill gets one (the action as given —
// `concept.delete` — the bundle, its path and the version it had) in the
// request that deleted it. All but the last request are unawaited: the last
// awaited one makes them durable. gone counts what this call deleted, and
// comes with the error when a request fails midway.
func (r *Repo) DeleteSkillsNotIn(ctx context.Context, bundleID string, paths []string, audit *AuditRow) (gone int64, err error) {
	const op = "delete missing skills"
	slug, err := r.bundleSlug(ctx, bundleID)
	if errors.Is(err, ErrNotFound) {
		return 0, nil // an unknown bundle has no skills to delete
	}
	if err != nil {
		return 0, opErr(op, err)
	}
	keep := make(map[string]bool, len(paths))
	for _, path := range paths {
		keep[path] = true
	}
	rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).Eq("bundle_id", bundleID).Eq("type", skillType).
		Props("$id", "path", "version"))
	if err != nil {
		return 0, opErr(op, err)
	}
	type candidate struct {
		id      int64
		path    string
		version int
	}
	var candidates []candidate
	for i := range rows {
		if err := rows[i].Err(); err != nil {
			return 0, fmt.Errorf("%s: %w", op, err)
		}
		if !keep[rows[i].Str("path")] {
			candidates = append(candidates, candidate{rows[i].ID(), rows[i].Str("path"), rows[i].Int("version")})
		}
	}
	b := &Bundle{ID: bundleID, Slug: slug}
	for i, c := range candidates {
		var opts []SendOption
		if i < len(candidates)-1 {
			opts = append(opts, Unawaited())
		}
		for tries := 2; tries > 0; tries-- {
			ans, err := r.Send(ctx, deleteConceptWrite(b, c.id, c.version, c.path, audit), opts...)
			if err != nil {
				return gone, fmt.Errorf("%s: %w", op, err)
			}
			if ans.Has("k") {
				gone++
				break
			}
			if !ans.Has("cn") {
				break // gone meanwhile: another's delete, not this call's
			}
			// Not taken: a live lease, or the skill moved on since the read.
			row, _, err := ans.Row("cr")
			if err != nil {
				return gone, fmt.Errorf("%s: %w", op, err)
			}
			if (row != nil && row.Int("version") == c.version) || tries == 1 {
				break // kept: held by a live lease, or moving under the prune
			}
			fresh, found, err := r.One(ctx, helixdb.LabelConcept, "$id", c.id, "path", "version")
			if err != nil {
				return gone, opErr(op, err)
			}
			if !found {
				break
			}
			c.path, c.version = fresh.Str("path"), fresh.Int("version")
		}
	}
	return gone, nil
}
