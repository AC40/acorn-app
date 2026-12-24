package acorntools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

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
	saveAnn := writes()
	saveAnn.Title = "Save a skill"
	return []tools.Tool{
		{
			Name: "skills_list", Kind: "acorn", Annotations: readOnly(),
			Description: "List the installed skills (name, description, folder). A skill is written instructions for one kind of task; read one with skill_read before you follow it.",
			InputSchema: obj(map[string]any{}),
			Handler: handler(func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
				list, err := p.Skills.List(ctx)
				if err != nil {
					return tools.Result{}, err
				}
				if len(list) == 0 {
					return tools.Text("No skills are installed. The user adds them in Settings › Skills, or you can save one with skill_create."), nil
				}
				out := make([]map[string]string, 0, len(list))
				for _, s := range list {
					out = append(out, map[string]string{"name": s.Name, "description": s.Description, "path": s.Path})
				}
				return jsonResult(out), nil
			}),
		},
		{
			Name: "skill_read", Kind: "acorn", Annotations: readOnly(),
			Description: "Read a skill: its SKILL.md instructions and the folder that holds its other files (scripts, templates). Call it before you follow a skill.",
			InputSchema: obj(map[string]any{"name": str("The skill's name, as skills_list shows it (without $).")}, "name"),
			Handler: handler(func(ctx context.Context, call tools.Call, a nameArgs) (tools.Result, error) {
				s, err := p.Skills.Get(ctx, trimDollar(a.Name))
				if errors.Is(err, skills.ErrNotFound) {
					return tools.Error(fmt.Sprintf("There is no skill named %q. skills_list shows the installed ones.", a.Name)), nil
				}
				if err != nil {
					return tools.Result{}, err
				}
				return tools.Text(fmt.Sprintf("Skill %s, folder %s (read-only; its other files are there).\n\n%s", s.Name, s.Path, s.Content)), nil
			}),
		},
		p.gated(tools.Tool{
			Name: "skill_create", Kind: "acorn", Annotations: saveAnn,
			Description: "Save a new skill to the library, for all bots. content is a whole SKILL.md: YAML frontmatter between --- lines with name (lowercase letters, digits, hyphens, at most 64 characters) and description (what it does and when to use it), then the instructions in markdown. Use it when the user asks you to remember a way of working as a skill.",
			InputSchema: obj(map[string]any{"content": str("The full SKILL.md text.")}, "content"),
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
		}, skillPreview),
	}
}

func trimDollar(s string) string {
	if len(s) > 0 && s[0] == '$' {
		return s[1:]
	}
	return s
}

// skillPreview shows the name of the skill on the approval card.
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
