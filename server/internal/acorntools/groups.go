package acorntools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

// GroupManager creates and changes group chats (engine.Engine).
type GroupManager interface {
	CreateGroup(ctx context.Context, in domain.GroupInput) (domain.Group, error)
	UpdateGroup(ctx context.Context, id string, in domain.GroupInput) (domain.Group, error)
}

type groupInfo struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Members    []groupMember `json:"members"`
	MaxAnswers int           `json:"maxAnswers"`
}

type groupMember struct {
	Handle string `json:"handle"`
	Name   string `json:"name"`
	Role   string `json:"role,omitempty"`
	Lead   bool   `json:"lead,omitempty"`
	You    bool   `json:"you,omitempty"`
}

func (p *Provider) groupInfo(ctx context.Context, g domain.Group, self string) groupInfo {
	out := groupInfo{ID: g.ID, Name: g.Name, MaxAnswers: g.MaxAnswers, Members: []groupMember{}}
	for i, id := range g.MemberIDs {
		b, err := p.Store.Bot(ctx, id)
		if err != nil {
			continue
		}
		out.Members = append(out.Members, groupMember{Handle: "@" + b.Handle, Name: b.Name, Role: b.Role, Lead: i == 0, You: b.ID == self})
	}
	return out
}

// groupTools: every bot sees the groups it is in; only a bot that may
// manage bots creates or changes groups (the user is asked first).
func (p *Provider) groupTools(self domain.Bot) []tools.Tool {
	out := []tools.Tool{{
		Name: "groups_list", Kind: "acorn", Annotations: readOnly(),
		Description: "List the group chats you are in, with their members (the first member leads the group). In a group, the user and several bots talk in one thread; you answer there when the user or another member addresses you with @your-handle.",
		InputSchema: obj(map[string]any{}),
		Handler: handler(func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
			gs, err := p.Store.GroupsOfBot(ctx, call.BotID)
			if err != nil {
				return tools.Result{}, err
			}
			if len(gs) == 0 {
				return tools.Text("You are in no group chat."), nil
			}
			var list []groupInfo
			for _, g := range gs {
				list = append(list, p.groupInfo(ctx, g, call.BotID))
			}
			return jsonResult(list), nil
		}),
	}}
	if !self.Permissions.ManageBots || p.Groups == nil {
		return out
	}
	type createArgs struct {
		Name    string   `json:"name"`
		Members []string `json:"members"`
	}
	type updateArgs struct {
		Group      string   `json:"group"`
		Name       *string  `json:"name"`
		Members    []string `json:"members"`
		MaxAnswers *int     `json:"maxAnswers"`
	}
	membersPreview := func(raw json.RawMessage) string {
		var a createArgs
		if json.Unmarshal(raw, &a) == nil {
			return strings.Join(a.Members, ", ")
		}
		return ""
	}
	out = append(out,
		p.gated(tools.Tool{
			Name: "group_create", Kind: "acorn", Annotations: writes(),
			Description: fmt.Sprintf("Create a group chat of %d to %d bots (@handles or ids; the first leads). The user is asked first.", domain.GroupMinMembers, domain.GroupMaxMembers),
			InputSchema: obj(map[string]any{
				"name":    str("Name of the group (optional; default: the members' names)."),
				"members": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Bots in the group, the lead first."},
			}, "members"),
			Handler: handler(func(ctx context.Context, call tools.Call, a createArgs) (tools.Result, error) {
				g, err := p.Groups.CreateGroup(ctx, domain.GroupInput{Name: domain.StrPtr(a.Name), MemberIDs: a.Members})
				if err != nil {
					return tools.Result{}, err
				}
				return jsonResult(p.groupInfo(ctx, g, call.BotID)), nil
			}),
		}, membersPreview),
		p.gated(tools.Tool{
			Name: "group_update", Kind: "acorn", Annotations: writes(),
			Description: "Rename a group chat, set its members (the whole list, the lead first) or how many bots answer a message that names nobody (maxAnswers, 1–10). The user is asked first.",
			InputSchema: obj(map[string]any{
				"group":      str("Group id or exact name."),
				"name":       str("New name (optional)."),
				"members":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "New member list (optional)."},
				"maxAnswers": num("Answers per message that names nobody (optional)."),
			}, "group"),
			Handler: handler(func(ctx context.Context, call tools.Call, a updateArgs) (tools.Result, error) {
				g, err := p.findGroup(ctx, a.Group)
				if err != nil {
					return tools.Result{}, err
				}
				g, err = p.Groups.UpdateGroup(ctx, g.ID, domain.GroupInput{Name: a.Name, MemberIDs: a.Members, MaxAnswers: a.MaxAnswers})
				if err != nil {
					return tools.Result{}, err
				}
				return jsonResult(p.groupInfo(ctx, g, call.BotID)), nil
			}),
		}, argString("group"), p.groupChanges),
	)
	return out
}

func (p *Provider) findGroup(ctx context.Context, ref string) (domain.Group, error) {
	ref = strings.TrimSpace(ref)
	if g, err := p.Store.Group(ctx, ref); err == nil {
		return g, nil
	}
	gs, err := p.Store.Groups(ctx)
	if err != nil {
		return domain.Group{}, err
	}
	var found []domain.Group
	for _, g := range gs {
		if strings.EqualFold(g.Name, ref) {
			found = append(found, g)
		}
	}
	switch len(found) {
	case 0:
		return domain.Group{}, errors.New("there is no group " + ref)
	case 1:
		return found[0], nil
	}
	return domain.Group{}, errors.New("more than one group is called " + ref + "; give the id")
}
