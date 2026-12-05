package mcp

import (
	"context"
	"encoding/json"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// Skill tools over service/skills.go. Writing a skill is the skills scope's
// alone: an agent must not be able to rewrite the skills it runs under.

var (
	skillListTool = &gomcp.Tool{
		Name:        "skill_list",
		Description: "List a bundle's skills: path, name, description, version; deprecated ones are left out.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(skillListSchema),
	}
	skillGetTool = &gomcp.Tool{
		Name: "skill_get",
		Description: "Read one skill: content is its file, the instruction text after the frontmatter; files lists the skill's other files, file one of them (its text and sha256). " +
			"Over the byte budget, trimmed — call again with offset=next_offset.",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(skillGetSchema),
	}
	skillPutTool = &gomcp.Tool{
		Name: "skill_put",
		Description: "Create or update a skill under skills/<name> from its description (when to use it), body (the instructions) and files (replaced as a set). " +
			"expected_version: absent no check, 0 the skill must not exist, n the stored version. Needs the skills scope.",
		Annotations: &versionedAdditive,
		InputSchema: json.RawMessage(skillPutSchema),
	}
	skillDeprecateTool = &gomcp.Tool{
		Name:        "skill_deprecate",
		Description: "Retire a skill: status deprecated, superseded_by optional; it leaves skill_list and stays readable. Needs the skills scope.",
		Annotations: &destructive,
		InputSchema: json.RawMessage(skillDeprecateSchema),
	}
)

type skillListInput struct {
	Bundle string `json:"bundle"`
}

type skillListOutput struct {
	Skills []service.SkillSummary `json:"skills"`
	// Truncated says the list was cut to the byte budget; SkillsTotal is how
	// many the bundle holds.
	Truncated   bool `json:"truncated,omitempty"`
	SkillsTotal int  `json:"skills_total,omitempty"`
}

type skillGetInput struct {
	Bundle string `json:"bundle"`
	Name   string `json:"name"`
	File   string `json:"file"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

// fileRef names one file of a skill without its content; size and sha256
// let a client compare what it cached.
type fileRef struct {
	Path      string `json:"path"`
	MediaType string `json:"media_type"`
	Size      int    `json:"size"`
	SHA256    string `json:"sha256"`
}

// skillGetOutput is a skill as memory_get answers a concept, plus either
// `files` — the skill's other files, without content — or, when a `file` was
// asked, `file`: then `content` is that file's text (in a window of the byte
// budget) and the other fields are the skill's.
type skillGetOutput struct {
	conceptOutput
	File  *fileRef  `json:"file,omitempty"`
	Files []fileRef `json:"files,omitempty"`
}

type skillPutInput struct {
	Bundle          string `json:"bundle"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	Body            string `json:"body"`
	ExpectedVersion int    `json:"expected_version"`
	// Files is nil when omitted (the files stay as they are) and an empty
	// slice for [] (they go).
	Files *[]service.SkillFileInput `json:"files"`
}

type skillPutOutput struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Name    string `json:"name"`
	Version int    `json:"version"`
	Created bool   `json:"created"`
	// Files is how many files the skill holds after the write.
	Files int `json:"files"`
	// Lint is as on memory_store: what the linter found in the skill as
	// stored, absent when nothing.
	Lint *service.LintCounts `json:"lint,omitempty"`
}

type skillDeprecateInput struct {
	Bundle       string `json:"bundle"`
	Name         string `json:"name"`
	SupersededBy string `json:"superseded_by"`
}

func (s *Server) skillList(ctx context.Context, _ *gomcp.CallToolRequest, in skillListInput) (*gomcp.CallToolResult, skillListOutput, error) {
	var out skillListOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	skills, err := s.svc.ListSkills(ctx, tok, in.Bundle)
	if err != nil {
		return fail("skill_list", err), out, nil
	}
	if skills == nil {
		skills = []service.SkillSummary{}
	}
	out.Skills = fitRows(s, skills, func(rows []service.SkillSummary) any {
		o := skillListOutput{Skills: rows}
		return &o
	})
	if len(out.Skills) < len(skills) {
		// No cursor: the service lists a whole bundle. The cut is said.
		out.Truncated, out.SkillsTotal = true, len(skills)
	}
	return nil, out, nil
}

func (s *Server) skillGet(ctx context.Context, _ *gomcp.CallToolRequest, in skillGetInput) (*gomcp.CallToolResult, skillGetOutput, error) {
	var out skillGetOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	v, err := s.svc.GetSkill(ctx, tok, in.Bundle, in.Name)
	if err != nil {
		return orFail(notFound("skill_get", in.Bundle, in.Name, "skill_list shows the skills of "+in.Bundle, err), "skill_get", err), out, nil
	}
	base := skillGetOutput{conceptOutput: viewOf(v)}
	if in.File != "" {
		f, err := s.svc.GetSkillFile(ctx, tok, in.Bundle, in.Name, in.File)
		if err != nil {
			return fail("skill_get", err), out, nil
		}
		if in.Offset > len(f.Content) {
			return invalid("skill_get", "offset %d is past the end of the file (%d bytes)", in.Offset, len(f.Content)), out, nil
		}
		base.File = &fileRef{Path: f.Path, MediaType: f.MediaType, Size: f.Size, SHA256: f.SHA256}
		out.File = base.File
		out.conceptOutput = s.window(&base.conceptOutput, f.Content, in.Offset, in.Limit)
		return nil, out, nil
	}
	if in.Offset > len(v.Content) {
		return invalid("skill_get", "offset %d is past the end of the file (%d bytes)", in.Offset, len(v.Content)), out, nil
	}
	files, err := s.svc.ListSkillFiles(ctx, tok, in.Bundle, in.Name)
	if err != nil {
		return fail("skill_get", err), out, nil
	}
	out.Files = make([]fileRef, 0, len(files))
	for i := range files {
		out.Files = append(out.Files, fileRef{Path: files[i].Path, MediaType: files[i].MediaType, Size: files[i].Size, SHA256: files[i].SHA256})
	}
	out.conceptOutput = s.window(&base.conceptOutput, v.Content, in.Offset, in.Limit)
	// The file list is part of the answer: cut, and said, when even the
	// metadata is over the budget.
	if !s.fits(&out) && len(out.Files) > 0 {
		out.Files = fitRows(s, out.Files, func(rows []fileRef) any {
			c := out
			c.Files = rows
			return &c
		})
		out.Truncated = true
	}
	return nil, out, nil
}

func (s *Server) skillPut(ctx context.Context, _ *gomcp.CallToolRequest, in skillPutInput) (*gomcp.CallToolResult, skillPutOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out skillPutOutput
	tok, res := s.require(ctx, store.ScopeSkills)
	if res != nil {
		return res, out, nil
	}
	var (
		v       *service.ConceptView
		created bool
		err     error
	)
	if in.Files != nil {
		// The files are validated before anything is written: a refused file
		// names its path and changes nothing of the skill.
		v, created, err = s.svc.PutSkillWithFiles(ctx, tok, in.Bundle, in.Name, in.Description, in.Body, *in.Files, in.ExpectedVersion)
	} else {
		v, created, err = s.svc.PutSkill(ctx, tok, in.Bundle, in.Name, in.Description, in.Body, in.ExpectedVersion)
	}
	if err != nil {
		return fail("skill_put", err), out, nil
	}
	out = skillPutOutput{Bundle: v.Bundle, Path: v.Path, Name: in.Name, Version: v.Version, Created: created}
	if in.Files != nil {
		out.Files = len(*in.Files)
	}
	out.Lint = s.lintCounts(v)
	return nil, out, nil
}

func (s *Server) skillDeprecate(ctx context.Context, _ *gomcp.CallToolRequest, in skillDeprecateInput) (*gomcp.CallToolResult, deprecateOutput, error) {
	var out deprecateOutput
	tok, res := s.require(ctx, store.ScopeSkills)
	if res != nil {
		return res, out, nil
	}
	v, err := s.svc.DeprecateSkill(ctx, tok, in.Bundle, in.Name, in.SupersededBy)
	if err != nil {
		return fail("skill_deprecate", err), out, nil
	}
	out = deprecateOutput{Bundle: v.Bundle, Path: v.Path, Status: v.Status, SupersededBy: v.SupersededBy, Version: v.Version}
	return nil, out, nil
}
