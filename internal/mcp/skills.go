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
		Name: "skill_list",
		Description: "List the skills of a bundle (concepts of type Skill): path, name, description, version, in name order. " +
			"A deprecated skill is left out. Read-only. Example: skill_list({bundle:\"ops\"})",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(skillListSchema),
	}
	skillGetTool = &gomcp.Tool{
		Name: "skill_get",
		Description: "Read one skill by name: content is the skill's file (its frontmatter and the instruction text an agent follows), with the status and version. " +
			"Does not write: skill_put does (and needs the skills scope). A long file comes back trimmed, with truncated=true and next_offset: call again with that offset. " +
			"Example: skill_get({bundle:\"ops\", name:\"deploy\"})",
		Annotations: &readOnly,
		InputSchema: json.RawMessage(skillGetSchema),
	}
	skillPutTool = &gomcp.Tool{
		Name: "skill_put",
		Description: "Create or update a skill under skills/<name> from its name, a one-sentence description (when to use it) and the instruction text (body). " +
			"An update keeps the keys this tool does not know. expected_version, when given, must be the stored version: another version is a conflict and nothing changes. " +
			"Writing a skill needs the skills scope; write alone is refused. Does not deprecate (skill_deprecate) or edit one section (memory_edit). " +
			"Example: skill_put({bundle:\"ops\", name:\"deploy\", description:\"How to deploy a release\", body:\"1. Tag the commit\\n2. ...\"})",
		Annotations: &versionedAdditive,
		InputSchema: json.RawMessage(skillPutSchema),
	}
	skillDeprecateTool = &gomcp.Tool{
		Name: "skill_deprecate",
		Description: "Retire a skill: status deprecated, with superseded_by when something replaces it. It leaves skill_list and stays readable; nothing is deleted. " +
			"Needs the skills scope. Example: skill_deprecate({bundle:\"ops\", name:\"deploy\", superseded_by:\"release\"})",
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
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

type skillPutInput struct {
	Bundle          string `json:"bundle"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	Body            string `json:"body"`
	ExpectedVersion int    `json:"expected_version"`
}

type skillPutOutput struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Name    string `json:"name"`
	Version int    `json:"version"`
	Created bool   `json:"created"`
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

func (s *Server) skillGet(ctx context.Context, _ *gomcp.CallToolRequest, in skillGetInput) (*gomcp.CallToolResult, conceptOutput, error) {
	var out conceptOutput
	tok, res := s.require(ctx, store.ScopeRead)
	if res != nil {
		return res, out, nil
	}
	v, err := s.svc.GetSkill(ctx, tok, in.Bundle, in.Name)
	if err != nil {
		return fail("skill_get", err), out, nil
	}
	if in.Offset > len(v.Content) {
		return invalid("skill_get", "offset %d is past the end of the file (%d bytes)", in.Offset, len(v.Content)), out, nil
	}
	out = s.concept(v, in.Offset, in.Limit)
	return nil, out, nil
}

func (s *Server) skillPut(ctx context.Context, _ *gomcp.CallToolRequest, in skillPutInput) (*gomcp.CallToolResult, skillPutOutput, error) {
	var out skillPutOutput
	tok, res := s.require(ctx, store.ScopeSkills)
	if res != nil {
		return res, out, nil
	}
	v, created, err := s.svc.PutSkill(ctx, tok, in.Bundle, in.Name, in.Description, in.Body, in.ExpectedVersion)
	if err != nil {
		return fail("skill_put", err), out, nil
	}
	out = skillPutOutput{Bundle: v.Bundle, Path: v.Path, Name: in.Name, Version: v.Version, Created: created}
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
