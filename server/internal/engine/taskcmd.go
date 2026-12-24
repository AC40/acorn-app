package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"acorn/internal/acp"
	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/outside"
	"acorn/internal/threads"
)

// startCommand runs a command task on a goroutine of its own.
func (e *Engine) startCommand(parent context.Context, t domain.Task) {
	ctx, cancel := context.WithTimeoutCause(parent, time.Duration(cmp.Or(t.TimeoutMinutes, 120))*time.Minute, errTaskTimeout)
	e.tasks.with(t.ID, func(l *taskLive) { l.cancel = cancel })
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		defer cancel()
		out, code, err := e.runCommandTask(ctx, t)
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
	}()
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

func (e *Engine) runCommandTask(ctx context.Context, t domain.Task) (output string, code int, err error) {
	bot, err := e.Store.Bot(ctx, t.WorkerID)
	if err != nil {
		return "", 0, errors.New("The bot of this task is gone.")
	}
	if !bot.Permissions.Shell {
		return "", 0, errors.New("The bot may not use the shell.")
	}
	bot.ThreadID = t.ThreadID
	data := domain.ToolCallData{ToolCallID: t.ID, Title: t.Prompt, Kind: "execute", Status: "in_progress",
		Input: domain.MustJSON(map[string]string{"command": t.Prompt}), Locations: nil}
	it := domain.Item{ThreadID: t.ThreadID, Kind: domain.KindToolCall, Author: threads.BotAuthor(bot), Status: domain.ItemStreaming,
		Text: domain.Ptr(domain.Truncate(t.Prompt, 200)), Data: domain.MustJSON(data)}
	bg := context.WithoutCancel(ctx)
	// A command that asked before a restart and never ran keeps its place.
	if old, ok := e.unstartedCommand(bg, t); ok {
		old.Status, old.Data = domain.ItemStreaming, it.Data
		it = old
		err = e.Writer.Update(bg, &it)
	} else {
		err = e.Writer.Create(bg, &it)
	}
	if err != nil {
		return "", 0, err
	}
	finish := func(out string, ok bool) {
		data.Status, it.Status = "completed", domain.ItemDone
		if !ok {
			data.Status, it.Status = "failed", domain.ItemError
		}
		data.Output = &out
		it.Data = domain.MustJSON(data)
		_ = e.Writer.Update(bg, &it)
	}
	if e.Approvals != nil {
		reason := t.Title // says what the command is for
		if strings.HasPrefix(t.Prompt, strings.TrimRight(reason, "….")) {
			reason = ""
		}
		req := approvals.Request{BotID: bot.ID, ThreadID: t.ThreadID, Kind: "execute", Tool: "task_command",
			Title: t.Title, Input: data.Input, Preview: t.Prompt, Reason: reason}
		mark := func(l []outside.Source) {
			for _, src := range l {
				src.BotID = bot.ID
				e.Approvals.MarkSession(bg, taskKey(bot.ID, t.ID), src)
			}
		}
		readFiles := func() {
			files := e.changedFiles(bg, bot, data)
			mark(keptIn(files))
			req.Scripts, req.ScriptsKey, req.ScriptsCut = "", "", false
			if len(files.all())+len(files.old)+len(files.hidden) > 0 {
				whole := false
				req.Scripts, req.ScriptsKey, whole = scriptsIn(t.Prompt, files)
				req.ScriptsCut = !whole
			}
		}
		readFiles()
		d := e.Approvals.Check(ctx, req)
		for tries := 0; d.Allowed; tries++ { // see permit
			seen := req.ScriptsKey
			if readFiles(); req.ScriptsKey == seen {
				break
			}
			if tries == 2 {
				d = approvals.Decision{Outcome: approvals.OutcomeReview, Answer: "The files that the command starts change all the time."}
				break
			}
			d = e.Approvals.Check(ctx, req)
		}
		if !d.Allowed && ctx.Err() != nil {
			// Stopped while it waited: it never ran, so there is nothing to show.
			it.Status = domain.ItemCancelled
			_ = e.Writer.Update(bg, &it)
			return "", 0, ctx.Err()
		}
		if !d.Allowed {
			msg := "The user did not allow this command."
			switch d.Outcome {
			case approvals.OutcomeExpired:
				msg = "Nobody answered the request for approval in time."
			case approvals.OutcomeRule, approvals.OutcomePreset:
				msg = "An approval rule blocks this command."
			}
			if t := d.DenialText(); t != "" {
				msg = t
			} else if d.Answer != "" {
				msg += " The user wrote: " + d.Answer
			}
			finish(msg, false)
			return "", 0, errors.New(msg)
		}
		mark(outsideOf(data)) // its output is read like that of the bot's own shell
	}
	cfg, err := e.sessionConfig(ctx, bot, "", "")
	if err != nil {
		finish(err.Error(), false)
		return "", 0, err
	}
	dir := e.taskDir(bot, t.ID)
	buf := &tailBuffer{}
	logPath := filepath.Join(dir, "output.log")
	if err := os.MkdirAll(dir, 0o755); err == nil {
		if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644); err == nil {
			buf.log = f
			defer f.Close()
		}
	}
	cfg.Env["ACORN_TASK_ID"] = t.ID
	if err := e.ownToken(ctx, &cfg, bot.ID, taskKey(bot.ID, t.ID)); err != nil {
		finish(err.Error(), false)
		return "", 0, err
	}
	shell := "/bin/bash"
	if _, err := os.Stat(shell); err != nil {
		shell = "/bin/sh"
	}
	name, args := cfg.Wrap.Apply(shell, []string{"-c", t.Prompt})
	cmd := exec.Command(name, args...)
	cmd.Dir = cfg.WorkDir
	cmd.Env = acp.BuildEnv(os.Environ(), cfg.Env)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout, cmd.Stderr = buf, buf
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		finish(err.Error(), false)
		return "", 0, fmt.Errorf("The command could not start: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var seen int64
	var werr error
	stop := ctx.Done()
	var kill <-chan time.Time
wait:
	for {
		select {
		case werr = <-done:
			break wait
		case <-stop:
			// Ask first, so that the program can clean up.
			stop = nil
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
			kill = time.After(3 * time.Second)
		case <-kill:
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		case <-tick.C:
			text, n := buf.text(4000)
			if n == seen {
				continue
			}
			seen = n
			data.Output = &text
			it.Data = domain.MustJSON(data)
			_ = e.Writer.Update(bg, &it)
			e.taskStep(t.ID, lastLine(text), false)
		}
	}
	// What the command left running in its group ends with it.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	out, n := buf.text(maxTaskResult)
	if n > maxTaskResult {
		out = "(only the end; the whole output is in " + logPath + ")\n" + out
	}
	var ee *exec.ExitError
	switch {
	case werr == nil, errors.Is(werr, exec.ErrWaitDelay):
	case errors.As(werr, &ee):
		code = ee.ExitCode()
	default:
		err = werr
	}
	finish(out, err == nil && code == 0 && ctx.Err() == nil)
	return out, code, err
}

// unstartedCommand finds the command in a task's thread that a restart ended
// before it printed or was refused.
func (e *Engine) unstartedCommand(ctx context.Context, t domain.Task) (domain.Item, bool) {
	items, err := e.Store.ItemsByKind(ctx, t.ThreadID, []string{domain.KindToolCall}, 0, 200)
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
