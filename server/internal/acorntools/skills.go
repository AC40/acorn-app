package acorntools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"acorn/internal/skills"
	"acorn/internal/tools"
)

func (p *Provider) skillTools() []tools.Tool {
	type nameArgs struct {
		Name string `json:"name"`
	}
	type createArgs struct {
		Content string `json:"content"`
	}
	return tools.Merge([]tools.Tool{
		{
			Name: "skills_list", Class: reads, Answer: tools.Clean,
			Description: "List the installed skills (name, description, folder). A skill is written instructions for one kind of task; read one with skill_read before you follow it.",
			InputSchema: tools.Schema(tools.Props{}),
			Handler: handler(func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
				list, err := p.Skills.List(ctx)
				if err != nil {
					return tools.Result{}, err
				}
				if len(list) == 0 {
					return tools.Text("No skills are installed. The user adds them in Library › Skills, or you can save one with skill_create."), nil
				}
				out := make([]map[string]string, 0, len(list))
				for _, s := range list {
					out = append(out, map[string]string{"name": s.Name, "description": s.Description, "path": s.Path})
				}
				return jsonResult(out), nil
			}),
		},
		{
			Name: "skill_read", Always: true, Class: reads, Answer: tools.Clean,
			Description: "Read a skill: its SKILL.md instructions and the folder that holds its other files (scripts, templates). Call it before you follow a skill. A skill is written instructions for one kind of task. Without name: list the installed skills (name, description, folder).",
			InputSchema: tools.Schema(tools.Props{"name": tools.Str("The skill's name, without $. Leave it out to list the skills.")}, "name"),
			Handler: handler(func(ctx context.Context, call tools.Call, a nameArgs) (tools.Result, error) {
				s, err := p.Skills.Get(ctx, strings.TrimPrefix(a.Name, "$"))
				if errors.Is(err, skills.ErrNotFound) {
					return tools.Error(fmt.Sprintf("There is no skill named %q. Without name, skill_read lists the installed ones.", a.Name)), nil
				}
				if err != nil {
					return tools.Result{}, err
				}
				return tools.Text(fmt.Sprintf("Skill %s, folder %s (read-only; its other files are there).\n\n%s", s.Name, s.Path, s.Content)), nil
			}),
		},
		p.gated(tools.Tool{
			Name: "skill_create", Title: "Save a skill", Class: steers, Answer: tools.Clean,
			Description: "Save a new skill to the library, for all bots. content is a whole SKILL.md: YAML frontmatter between --- lines with name (lowercase letters, digits, hyphens, at most 64 characters) and description (what it does and when to use it), then the instructions in markdown. Use it when the user asks you to remember a way of working as a skill.",
			InputSchema: tools.Schema(tools.Props{"content": tools.Str("The full SKILL.md text.")}, "content"),
			Handler: handler(func(ctx context.Context, call tools.Call, a createArgs) (tools.Result, error) {
				s, err := p.Skills.Create(ctx, a.Content, skills.SourceBot)
				if errors.Is(err, skills.ErrExists) {
					return tools.Error("A skill with this name already exists. Choose another name; only the user can replace a skill."), nil
				}
				if errors.Is(err, skills.ErrInvalid) {
					return tools.Error(err.Error()), nil
				}
				if err != nil {
					return tools.Result{}, err
				}
				return tools.Text(fmt.Sprintf("Saved the skill %s in %s.", s.Name, s.Path)), nil
			}),
		}, skillPreview, nil),
	}, tools.Tool{Name: "skill_read"}, nil)
}

func skillPreview(raw json.RawMessage) string {
	var a struct {
		Content string `json:"content"`
	}
	if json.Unmarshal(raw, &a) != nil {
		return ""
	}
	if m, err := skills.Parse(a.Content); err == nil {
		return "skill " + m.Name
	}
	return ""
}
