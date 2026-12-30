package acorntools

import (
	"context"
	"errors"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

func (p *Provider) notifyTool() tools.Tool {
	type notifyArgs struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	return tools.Tool{
		Name: "notify_user", Always: true, Class: works, Answer: tools.Clean,
		Description: "Send a notification to the user's devices. Use it when the user asked to be notified, and for results they should see when they are not watching the thread. Not needed for the result of a routine run: Acorn sends that itself.",
		InputSchema: tools.Schema(tools.Props{"title": tools.Str("Short title."), "body": tools.Str("The message.")}, "title", "body"),
		Handler: handler(func(ctx context.Context, call tools.Call, a notifyArgs) (tools.Result, error) {
			if strings.TrimSpace(a.Title) == "" {
				return tools.Result{}, errors.New("a notification needs a title")
			}
			if _, err := p.Notify.Notify(ctx, call.BotID, a.Title, a.Body, p.noteItem(ctx, call)); err != nil {
				return tools.Result{}, err
			}
			return tools.Text("Notification sent."), nil
		}),
	}
}

func (p *Provider) secretsListTool() tools.Tool {
	return tools.Tool{
		Name: "secrets_list", Class: reads, Answer: tools.Clean,
		Description: "List the names of secrets you may use (never values). Use them as {{secret:NAME}} in connection tool arguments and in the text of a computer_act step, or with `acorn secret run`.",
		InputSchema: tools.Schema(tools.Props{}),
		Handler: handler(func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
			bot, err := p.Store.Bot(ctx, call.BotID)
			if err != nil {
				return tools.Result{}, err
			}
			all, err := p.Store.Secrets(ctx)
			if err != nil {
				return tools.Result{}, err
			}
			var vs []map[string]string
			for _, s := range all {
				if domain.SecretAllowed(s, bot) {
					vs = append(vs, map[string]string{"name": s.Name, "label": s.Label, "description": s.Description})
				}
			}
			if len(vs) == 0 {
				return tools.Text("You have no secrets. Use secret_request to ask the user for one."), nil
			}
			return jsonResult(vs), nil
		}),
	}
}

func (p *Provider) goneTool() tools.Tool {
	return tools.Tool{
		Name: "shared_files_path", Class: reads, Answer: tools.Clean, Unlisted: true,
		Description: "Gone: the system prompt says where the shared folder is.",
		InputSchema: tools.Schema(tools.Props{}),
		Handler: handler(func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
			return tools.Text("The tool shared_files_path is gone. The folder that all bots share is " + p.Files.SharedDir() + ", also linked as shared in your home folder."), nil
		}),
	}
}
