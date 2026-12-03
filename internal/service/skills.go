package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Skills: concepts of type Skill whose body is the instruction text an agent
// follows. The frontmatter carries `name` and `description`, the two keys an
// Agent Skills SKILL.md has, so that a skills directory reads the same after
// an import. A skill's name is its address: PutSkill stores it under
// skills/<name>, which is what makes "unique inside the bundle" a check the
// store can do by path, with the frontmatter as the record.

// Skill errors. ErrForbidden (the scope) and store.ErrNotFound are the
// service's own; the transports map ErrInvalidSkill to 400, ErrNotASkill to
// 400, ErrExists and ErrVersionConflict to 409.
var (
	ErrNotASkill    = errors.New("capsa: not a skill")
	ErrInvalidSkill = errors.New("capsa: invalid skill")
)

const (
	skillsDir = "skills"
	// allSkillsLimit is a page big enough to hold every skill of a bundle:
	// the name checks walk them all.
	allSkillsLimit = 10000
)

// SkillSummary is one skill of the listing.
type SkillSummary struct {
	Path        string    `json:"path"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Version     int       `json:"version"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ListSkills lists the current skills of a bundle in path order, by name.
// A deprecated skill is left out, as memory_list leaves out any concept that
// is no longer current knowledge.
func (s *Service) ListSkills(ctx context.Context, tok *store.Token, slug string) ([]SkillSummary, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	rows, err := s.repo.ListConceptsByType(ctx, b.ID, okf.SkillType, store.TypedQuery{Statuses: []string{okf.StatusDraft, okf.StatusStable}})
	if err != nil {
		return nil, wrap("list skills", err)
	}
	out := make([]SkillSummary, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		out = append(out, SkillSummary{Path: r.Path, Name: skillName(r.Path, r.Frontmatter), Description: r.Description,
			Version: r.Version, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}

// skillName is the name of a skill row: the frontmatter `name`, else the
// last segment of its path (a skill imported from files that carry none).
func skillName(conceptPath string, frontmatter []byte) string {
	var fm map[string]any
	if json.Unmarshal(frontmatter, &fm) == nil { //nolint:errchkjson // any shape is fine, a missing name is not an error
		if n, ok := fm[okf.SkillNameKey].(string); ok {
			if n = strings.TrimSpace(n); n != "" {
				return n
			}
		}
	}
	return path.Base(conceptPath)
}

// GetSkill returns a skill by name; anything that is not a bare name is read
// as a concept id, so a skill stored under another path can be read too. A
// skill that is not under skills/<name> is found by its frontmatter name.
func (s *Service) GetSkill(ctx context.Context, tok *store.Token, slug, name string) (*ConceptView, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	c, err := s.findSkill(ctx, b, name)
	if err != nil {
		return nil, err
	}
	return s.view(ctx, b, c)
}

// findSkill resolves a name or a path to a Skill concept of the bundle.
func (s *Service) findSkill(ctx context.Context, b *store.Bundle, name string) (*store.Concept, error) {
	name = strings.TrimSpace(name)
	p := NormalizePath(name)
	if okf.ValidSkillName(p) {
		p = skillsDir + "/" + p
	} else if err := ValidatePath(p); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSkill, err)
	}
	c, err := s.repo.GetConcept(ctx, b.ID, p)
	if errors.Is(err, store.ErrNotFound) && okf.ValidSkillName(name) {
		if c, err = s.skillByName(ctx, b.ID, name); err != nil {
			return nil, err
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: skill %s", store.ErrNotFound, name)
	}
	if err != nil {
		return nil, wrap("get skill", err)
	}
	if c.Type != okf.SkillType {
		return nil, fmt.Errorf("%w: %s is a %s", ErrNotASkill, c.Path, c.Type)
	}
	return c, nil
}

// skillByName finds a skill by its frontmatter name when it is not under
// skills/<name>: a bundle imported from files that were written elsewhere.
func (s *Service) skillByName(ctx context.Context, bundleID, name string) (*store.Concept, error) {
	rows, err := s.repo.ListConceptsByType(ctx, bundleID, okf.SkillType, store.TypedQuery{Limit: allSkillsLimit})
	if err != nil {
		return nil, wrap("list skills", err)
	}
	for i := range rows {
		if skillName(rows[i].Path, rows[i].Frontmatter) == name {
			c, err := s.repo.GetConcept(ctx, bundleID, rows[i].Path)
			return c, wrap("get skill", err)
		}
	}
	return nil, store.ErrNotFound
}

// PutSkill stores a skill under skills/<name>: type Skill, name, title =
// name, description, and the body. A changed description or body is a new
// version; an unchanged one writes nothing. expectedVersion 0 is no check
// and any other value must be the stored version (ErrVersionConflict;
// StoredVersion reads the two) — for a skill that does not exist yet too.
// The options of a concept write apply on top: MustNotExist() makes the call
// a creation only, refused when the skill is already there. On an update
// the keys PutSkill does not know are kept (§4.1: a producer keeps what it
// did not change). created tells a new skill from a new version. The token
// needs the `skills` scope; `write` alone is refused.
func (s *Service) PutSkill(ctx context.Context, tok *store.Token, slug, name, description, body string, expectedVersion int, opts ...WriteOption) (*ConceptView, bool, error) {
	prepared, err := s.prepareSkill(ctx, tok, slug, name, description, body, expectedVersion, opts)
	if err != nil {
		return nil, false, err
	}
	v, _, err := s.PutConcept(ctx, tok, slug, prepared.path, prepared.content, prepared.opts...)
	if err != nil {
		return nil, false, err
	}
	return v, prepared.created, nil
}

// preparedSkill is what prepareSkill worked out: where the skill goes, its
// file, whether it is new, and the options its write takes.
type preparedSkill struct {
	path    string
	content string
	created bool
	opts    []WriteOption
}

// prepareSkill is PutSkill before the write: every check, and the file. The
// checks that need the database are reads ahead of it — the write's own
// conditions (the version, the type it overwrites) are checked in the
// write's transaction.
func (s *Service) prepareSkill(ctx context.Context, tok *store.Token, slug, name, description, body string, expectedVersion int, opts []WriteOption) (*preparedSkill, error) {
	name = strings.TrimSpace(name)
	if !okf.ValidSkillName(name) {
		return nil, fmt.Errorf("%w: a name is 1..64 characters of [a-z0-9-], got %q", ErrInvalidSkill, name)
	}
	p := skillsDir + "/" + name
	if err := ValidatePath(p); err != nil {
		return nil, fmt.Errorf("%w: %q is a reserved filename", ErrInvalidSkill, name) // index, log
	}
	description = strings.TrimSpace(description)
	if description == "" {
		return nil, fmt.Errorf("%w: a skill needs a description (one sentence: when to use it)", ErrInvalidSkill)
	}
	if expectedVersion < 0 {
		return nil, fmt.Errorf("%w: expected_version is 0 (no check) or a stored version, got %d", ErrInvalidSkill, expectedVersion)
	}
	if o := writeOpts(opts); o.versionChecked && o.expectedVersion < 0 {
		return nil, fmt.Errorf("%w: %d; 0 creates only, a stored version is 1 or more", ErrInvalidVersion, o.expectedVersion)
	}
	// The scope, before anything is written or created.
	if err := mayPutType(tok, okf.SkillType); err != nil {
		return nil, err
	}
	b, err := s.bundleForWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	existing, err := s.repo.GetConcept(ctx, b.ID, p)
	created := errors.Is(err, store.ErrNotFound)
	if err != nil && !created {
		return nil, wrap("get skill", err)
	}
	if !created && existing.Type != okf.SkillType {
		return nil, fmt.Errorf("%w: %s is a %s", ErrExists, p, existing.Type)
	}
	if created {
		if err := s.nameTaken(ctx, s.repo, b.ID, name, p); err != nil {
			return nil, err
		}
	}
	content := newSkillFile(name, description, body)
	if !created {
		if content, err = updateSkillFile(existing.Content, name, description, body); err != nil {
			return nil, fmt.Errorf("rewrite %s: %w", p, err)
		}
	}
	// The version check is the repository's, in the transaction of the write:
	// a skill that is not there yet refuses an expected version too. A
	// positive expectedVersion is one of the options; zero leaves the
	// caller's (MustNotExist, or nothing).
	opts = slices.Clone(opts)
	if expectedVersion > 0 {
		opts = append(opts, ExpectVersion(expectedVersion))
	}
	return &preparedSkill{path: p, content: content, created: created, opts: append(opts, auditAs("skill.put", nil))}, nil
}

// nameTaken refuses a second skill with the name under another path: the
// name is unique inside the bundle.
func (s *Service) nameTaken(ctx context.Context, repo *store.Repo, bundleID, name, conceptPath string) error {
	rows, err := repo.ListConceptsByType(ctx, bundleID, okf.SkillType, store.TypedQuery{Limit: allSkillsLimit})
	if err != nil {
		return wrap("list skills", err)
	}
	for i := range rows {
		if rows[i].Path != conceptPath && skillName(rows[i].Path, rows[i].Frontmatter) == name {
			return fmt.Errorf("%w: a skill named %s is at %s", ErrExists, name, rows[i].Path)
		}
	}
	return nil
}

// DeprecateSkill marks a skill deprecated, with an optional replacement. It
// is DeprecateConcept on the skill, so it changes a Skill and needs the
// `skills` scope like any other change of one.
func (s *Service) DeprecateSkill(ctx context.Context, tok *store.Token, slug, name, supersededBy string) (*ConceptView, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	c, err := s.findSkill(ctx, b, name)
	if err != nil {
		return nil, err
	}
	return s.DeprecateConcept(ctx, tok, slug, c.Path, supersededBy)
}

// newSkillFile is the concept of a new skill.
func newSkillFile(name, description, body string) string {
	var b strings.Builder
	b.WriteString("---\ntype: " + okf.SkillType + "\n")
	b.WriteString(okf.SkillNameKey + ": " + name + "\ntitle: " + name + "\n") // a name is plain YAML by its grammar
	writeYAML(&b, "description", description)
	writeBody(&b, "---\n", body)
	return b.String()
}

// updateSkillFile rewrites what PutSkill knows of an existing skill — the
// description and the body — and leaves every other key as it is.
func updateSkillFile(content, name, description, body string) (string, error) {
	content, err := setFrontmatterKeys(content, map[string]string{
		"type": okf.SkillType, okf.SkillNameKey: name, "title": name, "description": yamlValue(description),
	})
	if err != nil {
		return "", err
	}
	front, _, ok := okf.SplitFrontmatter(content)
	if !ok {
		return "", ErrInvalidConcept
	}
	var out strings.Builder
	writeBody(&out, front.String(), body)
	return out.String(), nil
}
