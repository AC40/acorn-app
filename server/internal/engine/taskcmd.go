package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"acorn/internal/acp"
	"acorn/internal/approvals"
	"acorn/internal/approvals/evidence"
	"acorn/internal/domain"
	"acorn/internal/threads"
)

// startCommand runs a command task on a goroutine of its own.
func (e *Engine) startCommand(parent context.Context, t domain.Task) {
	ctx, end := context.WithCancelCause(parent)
	cancel := func() { end(nil) }
	e.tasks.with(t.ID, func(l *taskLive) { l.cancel = cancel })
	e.spawn(func() {
		defer cancel()
		// The time counts from the start of the command, not while it waits for
		// the user's yes.
		var limit *time.Timer
		out, code, err := e.runCommandTask(ctx, t, func() {
			limit = time.AfterFunc(time.Duration(cmp.Or(t.TimeoutMinutes, 120))*time.Minute, func() { end(errTaskTimeout) })
		})
		if limit != nil {
			limit.Stop()
		}
		if parent.Err() != nil {
			return // the server stops
		}
		bg := context.WithoutCancel(parent)
		e.tasks.mu.Lock()
		defer e.tasks.mu.Unlock()
		cur, gerr := e.Store.Task(bg, t.ID)
		if gerr != nil || cur.State != domain.TaskRunning {
			return
		}
		live, _ := e.tasks.peek(t.ID)
		if out = strings.TrimSpace(out); out != "" {
			cur.Result = domain.Ptr(tail(out, maxTaskResult))
		}
		switch {
		case live.stopBy != "":
			cur.State, cur.StoppedBy = domain.TaskStopped, live.stopBy
		case errors.Is(context.Cause(ctx), errTaskTimeout):
			cur.State, cur.Error = domain.TaskFailed, domain.Ptr(fmt.Sprintf("It ran longer than %d minutes and was ended.", cur.TimeoutMinutes))
		case err != nil:
			cur.State, cur.Error = domain.TaskFailed, domain.Ptr(err.Error())
		case code != 0:
			cur.State, cur.ExitCode = domain.TaskFailed, &code
			cur.Error = domain.Ptr(fmt.Sprintf("The command ended with exit code %d.", code))
		default:
			cur.State, cur.ExitCode = domain.TaskDone, &code
		}
		e.endLocked(bg, cur)
	})
}

var errTaskTimeout = errors.New("the task ran too long")

// tailBuffer keeps the end of what a command writes and the whole of it in
// a log file.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	log *os.File
	n   int64
}

// maxTaskLog bounds the log file of a command.
const maxTaskLog = 64 << 20

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.log != nil && b.n < maxTaskLog {
		_, _ = b.log.Write(p)
	}
	b.n += int64(len(p))
	b.buf = append(b.buf, p...)
	if len(b.buf) > 2*maxTaskResult {
		b.buf = append(b.buf[:0:0], b.buf[len(b.buf)-maxTaskResult:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) text(n int) (string, int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return tail(strings.ToValidUTF8(string(b.buf), "�"), n), b.n
}

// runCommandTask asks for approval and runs the command; begins is called when
// it starts.
func (e *Engine) runCommandTask(ctx context.Context, t domain.Task, begins func()) (output string, code int, err error) {
	bot, err := e.Store.Bot(ctx, t.WorkerID)
	if err != nil {
		return "", 0, errors.New("The bot of this task is gone.")
	}
	if !bot.Permissions.Shell {
		return "", 0, errors.New("The bot may not use the shell.")
	}
	bot.ThreadID = t.ThreadID
	step, err := e.commandStep(ctx, bot, t)
	if err != nil {
		return "", 0, err
	}
	if err := e.allowCommand(ctx, bot, t, step.data); err != nil {
		if ctx.Err() != nil {
			// Stopped while it waited: it never ran, so there is nothing to show.
			step.item.Status = domain.ItemCancelled
			_ = e.Writer.Update(context.WithoutCancel(ctx), step.item)
			return "", 0, ctx.Err()
		}
		e.showOutput(ctx, step, err.Error(), "failed")
		return "", 0, err
	}
	buf := &tailBuffer{}
	whole := "is not kept"
	if f, err := e.openTaskLog(bot, t.ID); err != nil {
		e.Log.Warn("engine: the log of a command", "task", t.ID, "err", err)
	} else {
		buf.log = f
		defer f.Close()
		whole = "is in " + filepath.Join(e.taskDir(bot, t.ID), taskLog)
	}
	cmd, err := e.startProcess(ctx, bot, t, buf)
	if err != nil {
		e.showOutput(ctx, step, err.Error(), "failed")
		return "", 0, err
	}
	begins()
	code, err = watchProcess(ctx, cmd, buf, func(text string) {
		e.showOutput(ctx, step, text, "in_progress")
		e.taskStep(t.ID, lastLine(text), false)
	})
	out, n := buf.text(maxTaskResult)
	if n > maxTaskResult {
		out = "(only the end; the whole output " + whole + ")\n" + out
	}
	status := "completed"
	if err != nil || code != 0 || ctx.Err() != nil {
		status = "failed"
	}
	e.showOutput(ctx, step, out, status)
	return out, code, err
}

// commandStep makes the item that shows the command in the task's thread.
func (e *Engine) commandStep(ctx context.Context, bot domain.Bot, t domain.Task) (*toolCall, error) {
	step := &toolCall{data: domain.ToolCallData{ToolCallID: t.ID, Title: t.Prompt, Kind: "execute", Status: "in_progress",
		Input: domain.MustJSON(map[string]string{"command": t.Prompt})}}
	ctx = context.WithoutCancel(ctx)
	// A command that asked before a restart and never ran keeps its place.
	if old, ok := e.unstartedCommand(ctx, t); ok {
		old.Status, old.Data = domain.ItemStreaming, domain.MustJSON(step.data)
		step.item = &old
		return step, e.Writer.Update(ctx, step.item)
	}
	step.item = &domain.Item{ThreadID: t.ThreadID, Kind: domain.KindToolCall, Author: threads.BotAuthor(bot), Status: domain.ItemStreaming,
		Text: domain.Ptr(domain.Truncate(t.Prompt, 200)), Data: domain.MustJSON(step.data)}
	return step, e.Writer.Create(ctx, step.item)
}

// showOutput shows what the command has printed so far, or how it ended.
func (e *Engine) showOutput(ctx context.Context, step *toolCall, out, status string) {
	step.data.Output, step.data.Status = &out, status
	step.item.Data, step.item.Status = domain.MustJSON(step.data), toolItemStatus(status)
	_ = e.Writer.Update(context.WithoutCancel(ctx), step.item)
}

// allowCommand waits until the command may run. The error says in words why
// it may not.
func (e *Engine) allowCommand(ctx context.Context, bot domain.Bot, t domain.Task, step domain.ToolCallData) error {
	reason := t.Title // says what the command is for
	if strings.HasPrefix(t.Prompt, strings.TrimRight(reason, "….")) {
		reason = ""
	}
	session := domain.TaskSession(bot.ID, t.ID)
	d := e.checkAction(ctx, bot, session, step, approvals.Request{BotID: bot.ID, ThreadID: t.ThreadID, Kind: "execute", Tool: "task_command",
		Title: t.Title, Input: step.Input, Preview: t.Prompt, Reason: reason})
	if d.Allowed {
		// Its output is read like that of the bot's own shell.
		for _, src := range evidence.SourcesOf(step) {
			src.BotID = bot.ID
			e.Approvals.MarkSession(context.WithoutCancel(ctx), session, src)
		}
		return nil
	}
	if text := d.DenialText(); text != "" {
		return errors.New(text)
	}
	msg := "The user did not allow this command."
	switch d.Outcome {
	case approvals.OutcomeExpired:
		msg = "Nobody answered the request for approval in time."
	case approvals.OutcomeRule, approvals.OutcomePreset:
		msg = "An approval rule blocks this command."
	}
	if d.Answer != "" {
		msg += " The user wrote: " + d.Answer
	}
	return errors.New(msg)
}

// startProcess starts the command in the shell of the bot.
func (e *Engine) startProcess(ctx context.Context, bot domain.Bot, t domain.Task, out io.Writer) (*exec.Cmd, error) {
	cfg, err := e.sessionConfig(ctx, bot, domain.TaskSession(bot.ID, t.ID), "")
	if err != nil {
		return nil, err
	}
	// watchProcess ends it: it asks first.
	cmd := acp.ShellOf(cfg).Command(context.WithoutCancel(ctx), acp.Bash(), t.Prompt)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("The command could not start: %w", err)
	}
	return cmd, nil
}

// watchProcess waits for the end of a command and ends it when ctx does. show
// gets the end of the output while it grows.
func watchProcess(ctx context.Context, cmd *exec.Cmd, buf *tailBuffer, show func(string)) (code int, err error) {
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	// What the command left running in its group ends with it.
	defer func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }()
	var seen int64
	stop := ctx.Done()
	var kill <-chan time.Time
	for {
		select {
		case err := <-done:
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				return ee.ExitCode(), nil
			}
			if errors.Is(err, exec.ErrWaitDelay) {
				return 0, nil
			}
			return 0, err
		case <-stop:
			// Ask first, so that the program can clean up.
			stop = nil
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
			kill = time.After(3 * time.Second)
		case <-kill:
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		case <-tick.C:
			if text, n := buf.text(4000); n != seen {
				seen = n
				show(text)
			}
		}
	}
}

// taskLog is the name of the log in the folder of the task.
const taskLog = "output.log"

// openTaskLog makes the log of a command. The bot owns the folder and knows
// the id of the task before the command starts, so it can have put a link
// there: the server writes only inside the home, and into a new file.
func (e *Engine) openTaskLog(bot domain.Bot, taskID string) (*os.File, error) {
	dir, err := e.Files.EnsureHome(bot.Handle)
	if err != nil {
		return nil, err
	}
	home, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer home.Close()
	dir = filepath.Join("tasks", taskID)
	if err := home.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	p := filepath.Join(dir, taskLog)
	if err := home.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return home.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
}

// unstartedCommand finds the command in a task's thread that a restart ended
// before it printed or was refused.
func (e *Engine) unstartedCommand(ctx context.Context, t domain.Task) (domain.Item, bool) {
	items, err := e.Store.ItemsByKind(ctx, t.ThreadID, []domain.ItemKind{domain.KindToolCall}, 0, 200)
	if err != nil || len(items) == 0 {
		return domain.Item{}, false
	}
	it := items[len(items)-1]
	var d domain.ToolCallData
	if json.Unmarshal(it.Data, &d) != nil || it.Status != domain.ItemCancelled || d.Output != nil {
		return domain.Item{}, false
	}
	return it, true
}

// lastLine is the last line with text; programs that redraw a line with \r
// count as one line.
func lastLine(s string) string {
	lines := strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' })
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return ""
}
