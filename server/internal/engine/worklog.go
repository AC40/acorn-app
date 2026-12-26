package engine

import (
	"time"

	"acorn/internal/domain"
)

// The log says when work of bots starts and ends, and why. Never what it is about.

func (e *Engine) logTurnStart(bot domain.Bot, turnID string, in *input) {
	e.Log.Info("engine: turn started", "turn", turnID, "bot", bot.ID, "cause", in.kind, "brain", bot.Brain.Kind)
}

func (e *Engine) logTurnEnd(bot domain.Bot, turnID string, status domain.TurnStatus, took time.Duration, err error) {
	args := []any{"turn", turnID, "bot", bot.ID, "status", status, "ms", took.Milliseconds()}
	if err != nil {
		e.Log.Warn("engine: turn failed", append(args, "err", err)...)
		return
	}
	e.Log.Info("engine: turn ended", args...)
}

func (e *Engine) logTaskStart(t domain.Task, again bool) {
	msg := "engine: task started"
	if again {
		msg = "engine: task goes on"
	}
	e.Log.Info(msg, "task", t.ID, "bot", t.WorkerID, "kind", t.Kind, "cause", t.StartedBy)
}

func (e *Engine) logTaskEnd(t domain.Task) {
	args := []any{"task", t.ID, "bot", t.WorkerID, "kind", t.Kind, "state", t.State}
	if t.StartedAt != nil && t.FinishedAt != nil {
		args = append(args, "ms", t.FinishedAt.Sub(*t.StartedAt).Milliseconds())
	}
	switch {
	case t.StoppedBy != "":
		args = append(args, "cause", t.StoppedBy)
	case t.State == domain.TaskFailed && t.Error != nil:
		args = append(args, "err", *t.Error)
	}
	e.Log.Info("engine: task ended", args...)
}
