package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/domain"
	"acorn/internal/mcpx"
	"acorn/internal/tools"
	"acorn/internal/vault"
)

const notAvailable = "This connection is not available to you anymore."

func (s *Service) CallTool(ctx context.Context, connID string, call mcpx.ToolCall) (*mcp.CallToolResult, error) {
	c, err := s.hooks.Lookup(ctx, call.Session.BotID, connID)
	if err != nil {
		return mcpx.ErrorResult(notAvailable), nil
	}
	ctx = tools.WithCall(ctx, tools.Call{Session: call.Session})
	in := ApprovalInput{Session: call.Session, ConnectionID: c.ID, ConnectionName: c.Name, Tool: call.Name, Args: call.Args}
	if len(in.Args) == 0 || string(in.Args) == "null" {
		in.Args = json.RawMessage("{}")
	}
	return s.call(ctx, in, c), nil
}

func (s *Service) call(ctx context.Context, in ApprovalInput, c domain.Connection) *mcp.CallToolResult {
	u, _, err := s.ready(ctx, in, c)
	if err != nil {
		return s.notWorking(ctx, in, err)
	}
	var def *mcp.Tool
	for _, t := range u.toolList() {
		if t.Name == in.Tool {
			def = t
		}
	}
	if def == nil {
		return mcpx.ErrorResult(fmt.Sprintf("The connection %s has no tool %q.", c.Name, in.Tool))
	}
	in.Annotations = mcpx.AnnotationsFromMCP(def.Annotations)

	if ok, denial := s.hooks.Approve(ctx, in); !ok {
		return mcpx.ErrorResult(denial)
	}
	if c, err = s.hooks.Lookup(ctx, in.BotID, c.ID); err != nil {
		return mcpx.ErrorResult(notAvailable)
	}
	u, ses, err := s.ready(ctx, in, c)
	if err != nil {
		return s.notWorking(ctx, in, err)
	}

	hide, err := s.hooks.BotSecrets(ctx, in.BotID)
	if err != nil {
		s.log.Error("a call was not made: the secrets of the bot cannot be read", "bot", in.BotID, "error", err)
		return mcpx.ErrorResult("The call was not made: Acorn cannot read the secrets that it has to keep out of the result. Try again later.")
	}
	args, used, problem := s.fillIn(ctx, in)
	if problem != "" {
		return mcpx.ErrorResult(problem)
	}

	res, err := u.call(ctx, ses, in.Tool, args)
	if errors.Is(err, errRefusedBeforeRunning) {
		u.end(ses)
		if u, ses, err = s.ready(ctx, in, c); err != nil {
			return s.notWorking(ctx, in, err)
		}
		res, err = u.call(ctx, ses, in.Tool, args)
	}
	if err != nil {
		if errors.Is(err, mcp.ErrConnectionClosed) || errors.Is(err, io.EOF) || errors.Is(err, syscall.EPIPE) {
			u.drop(ses)
		}
		res = mcpx.ErrorResult("The call to " + c.Name + " failed: " + err.Error())
	}
	hide = maps.Clone(hide)
	maps.Copy(hide, ses.secrets)
	maps.Copy(hide, used)
	return s.fence(ctx, in, scrubResult(vault.NewScrubber(hide), res))
}

func (s *Service) notWorking(ctx context.Context, in ApprovalInput, err error) *mcp.CallToolResult {
	if errors.Is(err, ErrNotFound) {
		return mcpx.ErrorResult(notAvailable)
	}
	res := mcpx.ErrorResult("The connection " + in.ConnectionName + " is not working: " + err.Error())
	var he *HumanError
	if errors.As(err, &he) && he.State != "needs_auth" && he != errClosed {
		return s.fence(ctx, in, res)
	}
	return res
}

func (s *Service) fillIn(ctx context.Context, in ApprovalInput) (args json.RawMessage, used map[string]string, problem string) {
	used = map[string]string{}
	args, err := vault.ExpandJSON(ctx, in.Args, func(ctx context.Context, name string) (string, error) {
		return s.hooks.ResolveSecret(ctx, in.BotID, name)
	}, used)
	var pe *vault.PlaceholderError
	switch {
	case errors.As(err, &pe):
		return nil, nil, fmt.Sprintf("The secret %s is not available to you. Use secrets_list to see the secrets you can use, or ask the user to add it.", pe.Name)
	case err != nil:
		return nil, nil, "The arguments could not be read: " + err.Error()
	}
	return args, used, ""
}

func (s *Service) fence(ctx context.Context, in ApprovalInput, res *mcp.CallToolResult) *mcp.CallToolResult {
	if noWait(ctx) {
		return res
	}
	inside := res.Content
	if len(inside) == 0 {
		if res.StructuredContent == nil {
			return res
		}
		b, _ := json.Marshal(res.StructuredContent)
		inside = []mcp.Content{&mcp.TextContent{Text: string(b)}}
	}
	begin, end := s.hooks.FromOutside(ctx, in)
	if begin == "" {
		return res
	}
	out := *res
	out.Content = append(append([]mcp.Content{&mcp.TextContent{Text: begin}}, inside...), &mcp.TextContent{Text: end})
	return &out
}
