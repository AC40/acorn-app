package acorntools

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/memory"
	"acorn/internal/outside"
	"acorn/internal/tools"
)

// memoryView is a memory as a bot reads it.
type memoryView struct {
	ID      string            `json:"id"`
	Kind    domain.MemoryKind `json:"kind"`
	Content string            `json:"content"`
	Pinned  bool              `json:"pinned"`
	Shared  bool              `json:"shared"`
	// SaidBy is empty for what the user or the bot said.
	SaidBy    string    `json:"saidBy,omitempty"`
	NewerThan string    `json:"newerThan,omitempty"`
	Earlier   []string  `json:"earlier,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func memoryViews(ms []domain.Memory) []memoryView {
	out := make([]memoryView, 0, len(ms))
	for _, m := range ms {
		v := memoryView{ID: m.ID, Kind: m.Kind, Content: m.Content, Pinned: m.Pinned, Shared: m.BotID == nil, NewerThan: m.Over, UpdatedAt: m.UpdatedAt}
		if m.Source == domain.SourceOutside {
			v.SaidBy = m.SaidBy
		}
		for _, old := range m.Past {
			v.Earlier = append(v.Earlier, old.String())
		}
		out = append(out, v)
	}
	return out
}

func (p *Provider) memoryTools() []tools.Tool {
	type saveArgs struct {
		Content string            `json:"content"`
		Kind    domain.MemoryKind `json:"kind"`
		Shared  bool              `json:"shared"`
		From    string            `json:"from"`
	}
	type searchArgs struct {
		Query string `json:"query"`
	}
	type idArgs struct {
		ID string `json:"id"`
	}
	type updateArgs struct {
		ID      string `json:"id"`
		Content string `json:"content"`
		From    string `json:"from"`
	}
	// note keeps in mind that the session gets words of other people from a memory: a
	// mail must not lose its mark on the way through here.
	note := func(ctx context.Context, call tools.Call, ms []domain.Memory) {
		for _, who := range append(memory.SaidBy(ms), memory.PastSaidBy(ms)...) {
			p.Approvals.MarkOutside(ctx, outside.Source{Kind: "memory", Label: "What it remembers from " + who, BotID: call.BotID, TurnID: p.Engine.TurnOf(ctx, call)})
		}
	}
	own := func(ctx context.Context, botID, id string) (domain.Memory, error) {
		m, err := p.Memory.Get(ctx, id)
		if err != nil {
			return m, err
		}
		if m.BotID != nil && *m.BotID != botID {
			return m, errors.New("that memory belongs to another bot")
		}
		return m, nil
	}
	return []tools.Tool{
		{
			Name: "memory_save", Class: remembers, Answer: tools.Clean,
			Description: "Remember something for later: facts, preferences, decisions, people, how-tos. kind \"core\" is always shown to you; \"fact\" (default) and \"episode\" are found with memory_search. shared: true makes it visible to all bots. from: who says so, when you have it from a mail, a page or another text.",
			InputSchema: tools.Schema(tools.Props{
				"content": tools.Str("What to remember, as one self-contained statement. Of a person: the name, and what they are to the user or to somebody they know."),
				"kind":    tools.Enum("core, fact or episode", "core", "fact", "episode"),
				"shared":  tools.Flag("Share with all bots (default false)."),
				"from":    tools.Str("Only for something you read: who says it, with name and address, e.g. \"Anna Berg <anna@example.com>\"."),
			}, "content"),
			Handler: handler(func(ctx context.Context, call tools.Call, a saveArgs) (tools.Result, error) {
				var err error
				by, no := p.origin(ctx, call, a.Content, a.From)
				if no != nil {
					return *no, nil
				}
				owner := call.BotID
				if a.Shared {
					owner = ""
				}
				if a.Content, err = p.Memory.StillForgotten(ctx, call.BotID, a.Content); err != nil {
					return tools.Result{}, err
				}
				m, err := p.Memory.Tell(ctx, memory.Said{BotID: owner, Kind: a.Kind, Content: a.Content, By: by})
				if err != nil {
					return tools.Result{}, err
				}
				return tools.Text("Saved memory " + m.ID + "."), nil
			}),
		},
		{
			// Clean: the database is clean, and what others said is marked note by note.
			Name: "memory_search", Class: reads, Answer: tools.Clean,
			Description: "Search your memories (and shared ones) by words. saidBy means others said it, not the user; newerThan names the memory it is a newer report about: then the newer one is the current value. earlier is what it said before, and until when: never the answer to what is true now. Use it before answering questions about earlier conversations, people or preferences.",
			InputSchema: tools.Schema(tools.Props{"query": tools.Str("Words to search for.")}, "query"),
			Handler: handler(func(ctx context.Context, call tools.Call, a searchArgs) (tools.Result, error) {
				ms, err := p.Memory.Search(ctx, call.BotID, a.Query, 20)
				if err != nil {
					return tools.Result{}, err
				}
				if len(ms) == 0 {
					return tools.Text("No memories match."), nil
				}
				if ms, err = p.Memory.WithReports(ctx, ms); err != nil {
					return tools.Result{}, err
				}
				note(ctx, call, ms)
				return jsonResult(memoryViews(ms)), nil
			}),
		},
		{
			Name: "memory_list", Class: reads, Answer: tools.Clean,
			Description: "List your memories, pinned and newest first.",
			InputSchema: tools.Schema(tools.Props{}),
			Handler: handler(func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
				ms, err := p.Memory.List(ctx, call.BotID, "")
				if err != nil {
					return tools.Result{}, err
				}
				if len(ms) > 100 {
					ms = ms[:100]
				}
				note(ctx, call, ms)
				return jsonResult(memoryViews(ms)), nil
			}),
		},
		{
			Name: "memory_update", Class: remembers, Answer: tools.Clean,
			Description: "Correct a memory by id. Write only what is true now: Acorn keeps the old text with its date, as \"earlier\". from: who says so, when you have it from a mail, a page or another text.",
			InputSchema: tools.Schema(tools.Props{"id": tools.Str("Memory id."), "content": tools.Str("The corrected statement."), "from": tools.Str("Only for something you read: who says it, with name and address.")}, "id", "content"),
			Handler: handler(func(ctx context.Context, call tools.Call, a updateArgs) (tools.Result, error) {
				if _, err := own(ctx, call.BotID, a.ID); err != nil {
					return tools.Result{}, err
				}
				by, no := p.origin(ctx, call, a.Content, a.From)
				if no != nil {
					return *no, nil
				}
				content, err := p.Memory.StillForgotten(ctx, call.BotID, a.Content)
				if err != nil {
					return tools.Result{}, err
				}
				m, err := p.Memory.Correct(ctx, a.ID, content, by)
				if err != nil {
					return tools.Result{}, err
				}
				if m.ID != a.ID {
					return tools.Text("Kept as a newer report next to the old memory, as " + m.ID + "."), nil
				}
				return tools.Text("Updated."), nil
			}),
		},
		{
			Name: "memory_forget", Class: works, Answer: tools.Clean,
			Description: "Delete one memory by id, when it is wrong or there twice. When the user asks you to forget something, use forget_everywhere: this one leaves it in the chat, in files and in open work.",
			InputSchema: tools.Schema(tools.Props{"id": tools.Str("Memory id.")}, "id"),
			Handler: handler(func(ctx context.Context, call tools.Call, a idArgs) (tools.Result, error) {
				m, err := own(ctx, call.BotID, a.ID)
				if err != nil {
					return tools.Result{}, err
				}
				if !onlyRest(m.Content) {
					// Without the user, a text of others cannot make the bot
					// lose what they said. A report of others stays too, marked:
					// the chat, which may have used it, has to learn that it is over.
					if from, userTurn := p.Approvals.Reading(ctx, call.BotID, p.Engine.TurnOf(ctx, call)); len(from) > 0 && (!userTurn || !p.userDrops(ctx, call, m, from)) {
						if strings.HasPrefix(m.Content, noLongerTrue) {
							return tools.Text("It is noted as over already. It stays until the user wants it gone."), nil
						}
						last := from[len(from)-1]
						over, by := "This is over: done, dropped or no longer true.", last.Name()
						if m.Source == domain.SourceOutside {
							over = noLongerTrue + m.Content
							// Only the one who said it can take it back in their name.
							if len(last.Senders) == 1 && slices.Contains(addresses.FindAllString(strings.ToLower(m.SaidBy), -1), last.Senders[0]) {
								by = m.SaidBy
							} else if m.SaidBy != "" {
								over += " (said by " + m.SaidBy + ")"
							}
						}
						if _, err := p.Memory.Correct(ctx, a.ID, over, by); err != nil {
							return tools.Result{}, err
						}
						return tools.Text("Noted as over."), nil
					}
				}
				if err := p.Memory.Forget(ctx, a.ID); err != nil {
					return tools.Result{}, err
				}
				return tools.Text("Forgotten."), nil
			}),
		},
	}
}

var addresses = regexp.MustCompile(`[^\s<>()"',;]+@[^\s<>()"',;]+`)

// onlyRest: the user had the bot forget what this note was about, and it says
// nothing any more.
func onlyRest(note string) bool {
	return strings.Contains(note, memory.Gone) && len(strings.Fields(strings.ReplaceAll(note, memory.Gone, ""))) < 4
}

// noLongerTrue starts a report that a run has taken back.
const noLongerTrue = "No longer true: "
