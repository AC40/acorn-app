package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/threads"
	"acorn/internal/usertz"
)

// Voice calls have two halves of one bot. The voice half is a fast model
// that talks (internal/voice); the working half is the bot's own brain with
// its tools. The spoken words are items of the bot's thread, written with
// LogCall. Work goes to the brain with StartCallTask. The brain reads what
// was said without it (callLines) at the start of its next turn, so both
// halves know the whole conversation.

// callItemLimit is how many spoken lines the brain gets at most in one turn.
const callItemLimit = 80

func callSeenKey(botID string) string { return "voice_call_seen:" + botID }

// LogCall adds a line of a voice call to the bot's thread. The line starts
// no turn.
func (e *Engine) LogCall(ctx context.Context, botID, callID, role, text string, interrupted bool) (domain.Item, error) {
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		return domain.Item{}, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return domain.Item{}, errors.New("the line is empty")
	}
	it := domain.Item{ThreadID: bot.ThreadID, Status: domain.ItemDone, Text: &text}
	if role == "user" {
		it.Kind, it.Author = domain.KindUserMessage, threads.UserAuthor()
		it.Data = domain.MustJSON(domain.UserMessageData{Attachments: []domain.AttachmentRef{}, Voice: true, Call: callID})
	} else {
		it.Kind, it.Author = domain.KindAssistantMessage, threads.BotAuthor(bot)
		it.Data = domain.MustJSON(domain.CallLineData{Voice: true, Call: callID, Interrupted: interrupted})
	}
	if err := e.Writer.Create(ctx, &it); err != nil {
		return it, err
	}
	_ = e.Store.MarkRead(ctx, bot.ThreadID, it.Seq) // the user heard it
	return it, nil
}

// StartCallTask gives the bot's brain work from a voice call. itemID is the
// spoken line that asked for it ("" when unknown). It returns the id the
// turn will have and how many inputs run before it.
func (e *Engine) StartCallTask(ctx context.Context, botID, itemID, task string) (turnID string, ahead int, err error) {
	if _, err := e.Store.Bot(ctx, botID); err != nil {
		return "", 0, err
	}
	task = strings.TrimSpace(task)
	if task == "" {
		return "", 0, errors.New("the task is empty")
	}
	in := &input{kind: triggerUser, itemID: itemID, text: task, voice: true, callTask: true, turnID: domain.NewID()}
	if itemID != "" {
		if it, err := e.Store.Item(ctx, itemID); err == nil {
			in.seq = it.Seq
		}
	}
	a := e.actorFor(botID)
	a.mu.Lock()
	ahead = len(a.queue)
	if a.turn != nil {
		ahead++
	}
	a.mu.Unlock()
	a.enqueue(in)
	return in.turnID, ahead, nil
}

// CancelCallTask stops a task of a voice call, running or waiting.
func (e *Engine) CancelCallTask(botID, turnID string) bool {
	a := e.existingActor(botID)
	if a == nil || turnID == "" {
		return false
	}
	a.mu.Lock()
	for i, in := range a.queue {
		if in.callTask && in.turnID == turnID {
			a.queue = append(a.queue[:i], a.queue[i+1:]...)
			a.mu.Unlock()
			a.publishStatus()
			in.finish(turnOutcome{cancelled: true})
			return true
		}
	}
	a.mu.Unlock()
	if a.currentTurnID() != turnID {
		return false
	}
	return a.cancelTurn()
}

// callLines returns the spoken lines after seq that the brain has not read,
// oldest first, and the seq of the newest one.
func (e *Engine) callLines(ctx context.Context, bot domain.Bot, after int64) (string, int64) {
	items, err := e.itemsSeen(ctx, bot.ID, bot.ThreadID, []string{domain.KindUserMessage, domain.KindAssistantMessage}, 0, callItemLimit)
	if err != nil {
		return "", after
	}
	var b strings.Builder
	last := after
	for _, it := range items {
		if it.Seq <= after || !strings.Contains(string(it.Data), `"call":"`) {
			continue
		}
		var d domain.CallLineData
		if json.Unmarshal(it.Data, &d) != nil || d.Call == "" {
			continue
		}
		last = it.Seq
		who := "You (voice)"
		if it.Kind == domain.KindUserMessage {
			who = "User"
		}
		cut := ""
		if d.Interrupted {
			cut = " (interrupted here)"
		}
		fmt.Fprintf(&b, "%s: %s%s\n", who, oneLine(domain.Truncate(domain.Deref(it.Text), 1500)), cut)
	}
	return b.String(), last
}

// readCall puts the unread lines of voice calls into in. holds says whether
// the live session already knows the thread; if not, the handoff carries
// what came before the input.
func (e *Engine) readCall(ctx context.Context, bot domain.Bot, in *input, holds bool) {
	raw, _ := e.Store.Setting(ctx, callSeenKey(bot.ID))
	seen, _ := strconv.ParseInt(raw, 10, 64)
	if !holds && in.seq > 0 {
		seen = max(seen, in.seq-1)
	}
	lines, last := e.callLines(ctx, bot, seen)
	in.callLines = lines
	if last != seen || raw == "" {
		_ = e.Store.SetSetting(ctx, callSeenKey(bot.ID), strconv.FormatInt(last, 10))
	}
}

// callHeader frames a task from a voice call for the brain.
func callHeader(clock, lines string, tasks bool) string {
	var b strings.Builder
	b.WriteString("[" + clock + ". You are on a live voice call with the user. Your voice half, a fast model that speaks as you, handed you the task below because it needs your tools. ")
	b.WriteString("The user is waiting on the line: take the direct route and be quick. ")
	b.WriteString("Your final answer goes to your voice half, which tells the user the main point aloud; it also shows in the chat. ")
	b.WriteString("So start with the result, in a few plain sentences with the facts that matter (names, times, numbers). No preamble. ")
	if tasks {
		b.WriteString("Work that takes more than a minute or two belongs in a background task (task_start): then say only that it runs. Its result is told in the call, or stands in the chat when the call is over. ")
	}
	b.WriteString("What the user said comes from speech recognition, so names can be misspelled.]\n\n")
	if lines != "" {
		b.WriteString("What was said since your last turn:\n" + lines + "\n")
	}
	b.WriteString("Task: ")
	return b.String()
}

// callNote tells the brain, before a normal message, what was said in voice
// calls it was not part of.
func callNote(lines string) string {
	if lines == "" {
		return ""
	}
	return "[Since your last turn the user talked with your voice half (a fast model that speaks as you). What was said:\n" + lines + "]\n\n"
}

// CallPrompt is what the voice half knows: who the bot is, its instructions,
// its memories, its connections and the recent chat.
func (e *Engine) CallPrompt(ctx context.Context, bot domain.Bot) (string, error) {
	var b strings.Builder
	loc := usertz.Location(ctx, e.Store)
	now := e.cfg.Now().In(loc)
	fmt.Fprintf(&b, "# Who you are\n\nYou are %s", bot.Name)
	if r := strings.TrimSpace(bot.Role); r != "" {
		fmt.Fprintf(&b, " (%s)", strings.TrimSuffix(r, "."))
	}
	b.WriteString(", the user's own assistant. You know each other; this is one long relationship, not a first contact.\n")
	if s := strings.TrimSpace(bot.Instructions); s != "" {
		b.WriteString("\nThe user gave you these instructions. Follow them where they fit a spoken conversation:\n" + domain.Truncate(s, 6000) + "\n")
	}
	if e.Memory != nil {
		if core, err := e.Memory.Core(ctx, bot.ID); err == nil && len(core) > 0 {
			b.WriteString("\n# What you remember\n\n")
			budget := 6000
			for _, m := range core {
				line := "- " + oneLine(m.Content) + "\n"
				if budget -= len(line); budget < 0 {
					break
				}
				b.WriteString(line)
			}
		}
	}
	if conns, err := e.Store.Connections(ctx); err == nil {
		var names []string
		for _, c := range conns {
			if ConnectionAttached(c, bot) {
				names = append(names, c.Name)
			}
		}
		b.WriteString("\n# What you can reach through start_task\n\nThe web, your own Linux computer with files and code, reminders and routines, pages and notes in the app")
		if len(names) > 0 {
			b.WriteString(", and these connected services: " + strings.Join(names, ", "))
		}
		b.WriteString(".")
		if len(names) == 0 {
			b.WriteString(" No outside services (mail, calendar and so on) are connected yet; the user can add them in Settings.")
		}
		b.WriteString("\n")
	}
	if h := e.buildHandoff(ctx, bot, 0); h != nil {
		if h.Summary != "" {
			b.WriteString("\n# Earlier, in short\n\n" + domain.Truncate(h.Summary, 3000) + "\n")
		}
		if len(h.Recent) > 0 {
			b.WriteString("\n# The latest chat, oldest first\n\nMost of it was typed. Use it as background; do not copy its written style and do not bring it up unless it matters now.\n\n")
			var lines []string
			budget := 7000
			for i := len(h.Recent) - 1; i >= 0; i-- {
				t := h.Recent[i]
				who := t.Author
				if t.Role == "assistant" {
					who = "You"
				}
				l := who + ": " + domain.Truncate(oneLine(t.Text), 600) + "\n"
				if budget -= len(l); budget < 0 {
					break
				}
				lines = append(lines, l)
			}
			for i := len(lines) - 1; i >= 0; i-- {
				b.WriteString(lines[i])
			}
		}
	}
	fmt.Fprintf(&b, "\n# Now\n\nThe call started on %s, %s.\n", now.Format("Monday, 2 January 2006 at 15:04"), usertz.Label(loc))
	return b.String(), nil
}

// CallRecall searches the bot's memories and its thread for a voice call.
// It is a local lookup and answers in a few milliseconds.
func (e *Engine) CallRecall(ctx context.Context, bot domain.Bot, query string) string {
	var b strings.Builder
	if e.Memory != nil {
		if ms, err := e.Memory.Search(ctx, bot.ID, query, 6); err == nil {
			for _, m := range ms {
				b.WriteString("Memory: " + domain.Truncate(oneLine(m.Content), 400) + "\n")
			}
		}
	}
	hits, _, err := e.Store.SearchItems(ctx, query, store.SearchFilter{BotID: bot.ID, Limit: 6,
		Kinds: []string{domain.KindUserMessage, domain.KindAssistantMessage, domain.KindRoutineRun}, Now: e.cfg.Now()})
	if err == nil {
		loc := usertz.Location(ctx, e.Store)
		for _, h := range hits {
			it, err := e.Store.Item(ctx, h.ItemID)
			if err != nil {
				continue
			}
			who := "You"
			if it.Kind == domain.KindUserMessage {
				who = "User"
			}
			fmt.Fprintf(&b, "%s, %s: %s\n", it.CreatedAt.In(loc).Format("Mon 2 Jan 15:04"), who, domain.Truncate(oneLine(e.oneSeen(ctx, bot.ID, it)), 500))
		}
	}
	return b.String()
}
