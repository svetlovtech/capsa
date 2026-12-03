package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Skill files: the folder of a skill next to its SKILL.md (migration
// 000004). The SKILL.md is the Skill concept; every other file of the folder
// is a row of memory_skill_files — a path relative to the folder, a media
// type, a size, a content hash and the content, which is sealed like every
// content column. The associated data is the natural key (concept, path),
// known before the insert, so a value is sealed for the row it will have. A
// skill's files are replaced as a set; nothing of them is versioned.
//
// The vocabulary is spelled here for the statements below; okf is where it
// is defined, and TestSkillFileVocabulary keeps the two in step.
const skillType = "Skill"

// SkillFileInput is a skill file to store. The size and the hash are the
// store's to compute, from the content: a caller cannot get them wrong.
type SkillFileInput struct {
	Path      string `json:"path"`
	MediaType string `json:"media_type"`
	Content   string `json:"content"`
}

// SkillFileInfo is one file of a skill as a listing shows it: no content.
type SkillFileInfo struct {
	ID        int64     `db:"id" json:"id"`
	Path      string    `db:"path" json:"path"`
	MediaType string    `db:"media_type" json:"media_type"`
	Size      int       `db:"size" json:"size"`
	SHA256    string    `db:"sha256" json:"sha256"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}

// SkillFile is one file of a skill with its content, opened. ConceptID is
// the skill it belongs to: with the path, it is what the content was sealed
// for.
type SkillFile struct {
	SkillFileInfo
	ConceptID int64  `db:"concept_id" json:"concept_id"`
	Content   string `db:"content" json:"content"`
}

const skillFileColumns = `id AS id, path AS path, media_type AS media_type, size AS size, sha256 AS sha256,
	created_at AS created_at`

// SkillFileContent is a skill file with its content and the path of the
// skill (the concept) it belongs to: what an export writes back as folders.
type SkillFileContent struct {
	ConceptPath string `db:"concept_path" json:"concept_path"`
	SkillFile
}

// SkillConcept is a Skill concept of a bundle: its id, its path and its
// whole file, opened — the SKILL.md of a skill, wherever it is stored.
type SkillConcept struct {
	ID      int64  `db:"id" json:"id"`
	Path    string `db:"path" json:"path"`
	Content string `db:"content" json:"content"`
}

// SkillFilesAudit is the audit row a write of a skill's files records; the
// row commits with the files or not at all.
type SkillFilesAudit struct {
	TokenID  string `json:"token_id"`
	Actor    string `json:"actor"`
	BundleID string `json:"bundle_id"`
	Path     string `json:"path"`
}

// ReplaceSkillFiles stores files as the whole set of the concept's skill
// files, replacing the previous ones, in one transaction: an empty list
// removes them all. The concept must exist (a foreign key says so). Every
// value is sealed for its (concept, path) — the natural key — never for the
// row's id, which the insert assigns. With an audit row, the two commit
// together: a change no audit row mentions never happened.
func (r *Repo) ReplaceSkillFiles(ctx context.Context, conceptID int64, files []SkillFileInput, audit *SkillFilesAudit) error {
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		return r.skillFilesInTx(ctx, tx, conceptID, files, audit)
	})
	if err != nil {
		return fmt.Errorf("replace skill files: %w", mapErr(err))
	}
	return nil
}

// skillFilesInTx is ReplaceSkillFiles' step inside the transaction. It takes
// the transaction so that a concept and its files can be one commit as soon
// as the concept's own write (store.UpsertConcept) is tx-aware; today they
// are two commits, in that order.
func (r *Repo) skillFilesInTx(ctx context.Context, tx pgx.Tx, conceptID int64, files []SkillFileInput, audit *SkillFilesAudit) error {
	// The concept's row lock comes first, in the mode the foreign key of the
	// insert takes anyway (FOR KEY SHARE): the mass rewrite locks concepts
	// before skill files, and a write that takes them in the same order waits
	// for it instead of deadlocking with it.
	if _, err := tx.Exec(ctx, `SELECT id FROM memory_concepts WHERE id = $1 FOR KEY SHARE`, conceptID); err != nil {
		return fmt.Errorf("lock skill: %w", mapErr(err))
	}
	if _, err := tx.Exec(ctx, `DELETE FROM memory_skill_files WHERE concept_id = $1`, conceptID); err != nil {
		return fmt.Errorf("delete skill files: %w", mapErr(err))
	}
	if len(files) > 0 {
		batch := &pgx.Batch{}
		for _, f := range files {
			sealed, err := r.seal(f.Content, skillFileAAD(conceptID, f.Path)+"content")
			if err != nil {
				return err
			}
			batch.Queue(`INSERT INTO memory_skill_files (concept_id, path, media_type, size, sha256, content)
				VALUES ($1, $2, $3, $4, $5, $6)`, conceptID, f.Path, f.MediaType, len(f.Content), contentHash(f.Content), sealed)
		}
		if err := tx.SendBatch(ctx, batch).Close(); err != nil {
			return fmt.Errorf("insert skill files: %w", err)
		}
	}
	// The audit row is written for an empty set too: removing every file is
	// a write. Under the audit lock, like every row.
	if audit != nil {
		detail, _ := json.Marshal(map[string]int{"files": len(files)}) //nolint:errchkjson // a count
		if err := lockAudit(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO memory_audit_log (token_id, actor, action, bundle_id, path, detail)
			VALUES ($1::uuid, $2, $3, $4::uuid, $5, $6)`, nullIfEmpty(audit.TokenID), audit.Actor, skillFilesAction,
			nullIfEmpty(audit.BundleID), audit.Path, detail); err != nil {
			return fmt.Errorf("audit skill files: %w", mapErr(err))
		}
	}
	return nil
}

// skillFilesAction is the audit action of a write of a skill's files; the
// detail holds how many the skill holds afterwards.
const skillFilesAction = "skill.replace_files"

// ListSkillFiles lists the files of a skill without their content, in path order.
func (r *Repo) ListSkillFiles(ctx context.Context, conceptID int64) ([]SkillFileInfo, error) {
	rows, err := r.db.Query(ctx, `SELECT `+skillFileColumns+` FROM memory_skill_files WHERE concept_id = $1 ORDER BY path`, conceptID)
	if err != nil {
		return nil, fmt.Errorf("list skill files: %w", mapErr(err))
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[SkillFileInfo])
	if err != nil {
		return nil, fmt.Errorf("list skill files: %w", mapErr(err))
	}
	return out, nil
}

// GetSkillFile returns one file of a skill with its content, opened;
// ErrNotFound when the skill has no file of that path.
func (r *Repo) GetSkillFile(ctx context.Context, conceptID int64, filePath string) (*SkillFile, error) {
	rows, err := r.db.Query(ctx, `SELECT concept_id AS concept_id, `+skillFileColumns+`, content AS content
		FROM memory_skill_files WHERE concept_id = $1 AND path = $2`, conceptID, filePath)
	if err != nil {
		return nil, fmt.Errorf("get skill file: %w", mapErr(err))
	}
	f, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[SkillFile])
	if err != nil {
		return nil, fmt.Errorf("get skill file: %w", mapErr(err))
	}
	if f.Content, err = r.open(f.Content, skillFileAAD(f.ConceptID, f.Path)+"content"); err != nil {
		return nil, err
	}
	return &f, nil
}

// ListSkillFileContents returns every skill file of the bundle with its
// content, opened, each with the path of its skill: what an export writes
// back as folders. In skill path order, then file path.
func (r *Repo) ListSkillFileContents(ctx context.Context, bundleID string) ([]SkillFileContent, error) {
	rows, err := r.db.Query(ctx, `SELECT c.path AS concept_path, f.concept_id AS concept_id, f.id AS id, f.path AS path,
		f.media_type AS media_type, f.size AS size, f.sha256 AS sha256, f.created_at AS created_at, f.content AS content
		FROM memory_skill_files f JOIN memory_concepts c ON c.id = f.concept_id
		WHERE c.bundle_id = $1::uuid ORDER BY c.path, f.path`, bundleID)
	if err != nil {
		return nil, fmt.Errorf("list skill file contents: %w", mapErr(err))
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[SkillFileContent])
	if err != nil {
		return nil, fmt.Errorf("list skill file contents: %w", mapErr(err))
	}
	for i := range out {
		if out[i].Content, err = r.open(out[i].Content, skillFileAAD(out[i].ConceptID, out[i].Path)+"content"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ListSkillConcepts returns every Skill concept of the bundle with its whole
// file, opened, in path order.
func (r *Repo) ListSkillConcepts(ctx context.Context, bundleID string) ([]SkillConcept, error) {
	rows, err := r.db.Query(ctx, `SELECT id AS id, path AS path, content AS content FROM memory_concepts
		WHERE bundle_id = $1::uuid AND type = '`+skillType+`' ORDER BY path`, bundleID)
	if err != nil {
		return nil, fmt.Errorf("list skill concepts: %w", mapErr(err))
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[SkillConcept])
	if err != nil {
		return nil, fmt.Errorf("list skill concepts: %w", mapErr(err))
	}
	for i := range out {
		if out[i].Content, err = r.open(out[i].Content, conceptAAD(bundleID, out[i].Path)+"content"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// DeleteSkillsNotIn removes the Skill concepts of the bundle whose path is
// not in paths — the skills a skills directory no longer holds — and, through
// the foreign key, their files and versions. Returns how many concepts went.
func (r *Repo) DeleteSkillsNotIn(ctx context.Context, bundleID string, paths []string) (int64, error) {
	ct, err := r.db.Exec(ctx, `DELETE FROM memory_concepts
		WHERE bundle_id = $1::uuid AND type = '`+skillType+`' AND NOT (path = ANY($2::text[]))`, bundleID, toArray(paths))
	if err != nil {
		return 0, fmt.Errorf("delete missing skills: %w", err)
	}
	return ct.RowsAffected(), nil
}

// contentHash is the hex SHA-256 of a file's content.
func contentHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
