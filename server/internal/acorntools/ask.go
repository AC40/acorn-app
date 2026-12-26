package acorntools

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/secrets"
	"acorn/internal/store"
	"acorn/internal/tools"
)

// Tools that ask the user for something: an answer, or a secret.

// Limits of ask_user.
const (
	maxQuestions = 6
	maxOptions   = 12
)

type questionArg struct {
	Question string   `json:"question"`
	Options  []string `json:"options"`
	Multiple bool     `json:"multiple"`
}

type askArgs struct {
	questionArg
	Questions []questionArg `json:"questions"`
}

// asked checks the arguments and returns the questions.
func (a askArgs) asked() ([]domain.Question, error) {
	list := a.Questions
	if strings.TrimSpace(a.Question) != "" {
		list = append([]questionArg{a.questionArg}, list...)
	}
	if len(list) == 0 {
		return nil, errors.New("the question is empty")
	}
	if len(list) > maxQuestions {
		return nil, fmt.Errorf("at most %d questions at a time", maxQuestions)
	}
	out := make([]domain.Question, 0, len(list))
	for i, q := range list {
		text := strings.TrimSpace(q.Question)
		if text == "" {
			return nil, fmt.Errorf("question %d is empty", i+1)
		}
		if len(q.Options) > maxOptions {
			return nil, fmt.Errorf("at most %d options for a question", maxOptions)
		}
		dq := domain.Question{ID: fmt.Sprintf("q%d", i+1), Text: text, Multiple: q.Multiple, Options: []domain.ApprovalOption{}}
		for _, o := range q.Options {
			if o = strings.TrimSpace(o); o != "" {
				dq.Options = append(dq.Options, domain.ApprovalOption{ID: fmt.Sprintf("option_%d", len(dq.Options)+1), Name: o, Kind: "answer"})
			}
		}
		dq.Multiple = dq.Multiple && len(dq.Options) > 1
		out = append(out, dq)
	}
	return out, nil
}

func (p *Provider) askTool() tools.Tool {
	question := func(extra map[string]any) map[string]any {
		m := map[string]any{
			"question": tools.Str("The question."),
			"options":  tools.List("Possible answers (optional). The user can always write their own."),
			"multiple": tools.Flag("The user may choose several options (default false)."),
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	return tools.Tool{
		Name: "ask_user", Class: waits, Answer: tools.Clean,
		Description: "Ask the user and wait for the answer. Offer options when the answer is a choice; set multiple when several can be right. Put questions that belong together into one call (questions, at most 6) instead of asking one after the other. The user can answer with files and pictures. If the call ends before the user answers, the question stays open and the answer comes to you as a message. Use it only for a choice that is really the user's; do not use it in a routine run, where nobody is there to answer. Never ask for a password or key here: use secret_request.",
		InputSchema: tools.Schema(question(map[string]any{
			"questions": map[string]any{"type": "array", "description": "Several questions on one card, in place of question.", "items": tools.Schema(question(nil), "question")},
		})),
		Handler: handler(func(ctx context.Context, call tools.Call, a askArgs) (tools.Result, error) {
			qs, err := a.asked()
			if err != nil {
				return tools.Result{}, err
			}
			// One plain question keeps the form that every client knows.
			opts := qs[0].Options
			if len(opts) == 0 {
				opts = []domain.ApprovalOption{{ID: "reply", Name: "Reply", Kind: "text"}}
			}
			req := approvals.Request{BotID: call.BotID, TurnID: p.Engine.TurnOf(ctx, call), Kind: approvals.KindQuestion, Server: "acorn", Tool: "ask_user",
				Title: qs[0].Text, Options: opts}
			if len(qs) > 1 || qs[0].Multiple {
				req.Questions = qs
			}
			if len(qs) > 1 {
				req.Title = fmt.Sprintf("%d questions: %s", len(qs), qs[0].Text)
				req.Options = []domain.ApprovalOption{{ID: "reply", Name: "Reply", Kind: "text"}}
			}
			d := p.Approvals.Ask(ctx, req)
			if !d.Allowed {
				return tools.Text(denied(d, "The user dismissed the question.", "The user did not answer in time.")), nil
			}
			sep := " "
			if len(qs) > 1 {
				sep = "\n"
			}
			res := tools.Text("The user answered:" + sep + engine.AnswerText(opts, d))
			res.Content = append(res.Content, p.attachments(ctx, call.BotID, d.Attachments)...)
			return res, nil
		}),
	}
}

// attachments turns the files of an answer into tool content.
func (p *Provider) attachments(ctx context.Context, botID string, atts []domain.AttachmentRef) []tools.Content {
	if len(atts) == 0 {
		return nil
	}
	bot, err := p.Store.Bot(ctx, botID)
	if err != nil {
		return nil
	}
	var out []tools.Content
	for _, b := range p.Engine.AttachmentBlocks(ctx, bot, atts) {
		switch b.Type {
		case "image":
			out = append(out, tools.Content{Type: "image", MimeType: b.MimeType, Data: b.Data})
		case "text":
			out = append(out, tools.Content{Type: "text", Text: strings.TrimSpace(b.Text)})
		}
	}
	return out
}

func (p *Provider) secretRequestTool() tools.Tool {
	type args struct {
		Name    string `json:"name"`
		Label   string `json:"label"`
		Reason  string `json:"reason"`
		URL     string `json:"url"`
		Replace bool   `json:"replace"`
	}
	return tools.Tool{
		Name: "secret_request", Class: works, Answer: tools.Clean,
		Description: "Ask the user for a password, token or key that you need. They type it on a secure card and it goes straight into the vault; you never see the value, only that it is there. Then use it by its name: {{secret:NAME}} in tool arguments, or `acorn secret run`. Never ask for such a value in the chat. If the call ends before the user answers, the request stays open and you get a message.",
		InputSchema: tools.Schema(tools.Props{
			"name":    tools.Str("Name of the secret in UPPER_SNAKE_CASE, e.g. GITHUB_TOKEN."),
			"label":   tools.Str("What it is, in a few words, e.g. \"GitHub token (read access)\"."),
			"reason":  tools.Str("One short sentence for the user: what you need it for."),
			"url":     tools.Str("Page where the user can make or find it (optional, https)."),
			"replace": tools.Flag("Set when the stored value no longer works and the user must enter a new one."),
		}, "name", "reason"),
		Handler: handler(func(ctx context.Context, call tools.Call, a args) (tools.Result, error) {
			name := strings.TrimSpace(a.Name)
			if !secrets.ValidName(name) {
				return tools.Result{}, errors.New("the name must be UPPER_SNAKE_CASE, for example GITHUB_TOKEN")
			}
			if a.URL != "" {
				if u, err := url.Parse(a.URL); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
					return tools.Result{}, errors.New("url must be an https address")
				}
			}
			bot, err := p.Store.Bot(ctx, call.BotID)
			if err != nil {
				return tools.Result{}, err
			}
			old, err := p.Store.Secret(ctx, name)
			exists := err == nil
			switch {
			case err != nil && !errors.Is(err, store.ErrNotFound):
				return tools.Result{}, err
			case exists && !domain.SecretAllowed(old, bot):
				return tools.Text("There is already a secret named " + name + " that you may not use. Ask the user to allow it for you in Settings › Secrets, or choose another name."), nil
			case exists && !a.Replace:
				return tools.Text("The secret " + name + " is already there and you may use it by its name. If its value no longer works, call this again with replace: true."), nil
			}
			label := domain.Truncate(strings.TrimSpace(a.Label), 120)
			title := "Give the secret " + name
			if exists {
				title = "Enter a new value for the secret " + name
			}
			d := p.Approvals.Ask(ctx, approvals.Request{BotID: call.BotID, TurnID: p.Engine.TurnOf(ctx, call), Kind: approvals.KindSecretRequest,
				Server: "acorn", Tool: "secret_request", Title: title, Reason: a.Reason,
				SecretRequest: &domain.SecretAsk{Name: name, Label: label, URL: a.URL, Replaces: exists},
				Options:       []domain.ApprovalOption{{ID: domain.DecisionDeny, Name: "Not now", Kind: domain.DecisionDeny}}})
			if d.Allowed {
				return tools.Text("The user saved the secret " + name + ". Use it by its name; you cannot read the value."), nil
			}
			return tools.Text(denied(d, "The user did not give the secret.", "The user did not answer in time.")), nil
		}),
	}
}
