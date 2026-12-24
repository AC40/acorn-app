package api

import (
	"net/http"
	"strconv"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/store"
)

// --- background tasks ---

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	f := store.TaskFilter{BatchID: q.Get("batchId"), Limit: 100, Live: true}
	if id := q.Get("botId"); id != "" {
		b, err := s.Store.Bot(r.Context(), id)
		if err != nil {
			return toNotFound(err, "bot")
		}
		f.BotID = b.ID
	}
	switch q.Get("state") {
	case "", "all":
	case "open":
		f.States = []string{domain.TaskQueued, domain.TaskRunning}
	case "ended":
		f.States = []string{domain.TaskDone, domain.TaskFailed, domain.TaskStopped}
	default:
		return invalidErr("state must be open, ended or all")
	}
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 && n <= 500 {
		f.Limit = n
	}
	ts, err := s.Engine.Tasks(r.Context(), f)
	if err != nil {
		return err
	}
	writeJSON(w, 200, ts)
	return nil
}

// startTask starts one task for the user ("Run in background").
func (s *Server) startTask(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		BotID  string        `json:"botId"`
		Title  string        `json:"title"`
		Prompt string        `json:"prompt"`
		Chat   *bool         `json:"withChat"` // default true
		Brain  *domain.Brain `json:"brain"`
		// As on a message.
		Attachments []domain.AttachmentRef `json:"attachments"`
		Mentions    []domain.Mention       `json:"mentions"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.Prompt) == "" {
		return invalidErr("the task is empty")
	}
	sp := domain.TaskSpec{Title: in.Title, Prompt: in.Prompt, Brain: in.Brain, Context: "chat"}
	if in.Chat != nil && !*in.Chat {
		sp.Context = ""
	}
	b, err := s.Store.Bot(r.Context(), in.BotID)
	if err != nil {
		return toNotFound(err, "bot")
	}
	ts, err := s.Engine.StartTasks(r.Context(), engine.TaskStart{OwnerID: b.ID, Specs: []domain.TaskSpec{sp}, ByUser: true,
		Message: &engine.MessageInput{Attachments: in.Attachments, Mentions: in.Mentions}})
	if err != nil {
		return err
	}
	writeJSON(w, 201, ts[0])
	return nil
}

type taskDetail struct {
	domain.Task
	Usage *taskUsage `json:"usage,omitempty"`
}

type taskUsage struct {
	InputTokens  int64   `json:"inputTokens"`
	OutputTokens int64   `json:"outputTokens"`
	CostUSD      float64 `json:"costUsd"`
}

func (s *Server) getTask(w http.ResponseWriter, r *http.Request) error {
	t, err := s.Engine.Task(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "task")
	}
	d := taskDetail{Task: t}
	if in, out, cost, err := s.Store.TaskUsage(r.Context(), t.ThreadID); err == nil && in+out > 0 {
		d.Usage = &taskUsage{in, out, cost}
	}
	writeJSON(w, 200, d)
	return nil
}

func (s *Server) stopTask(w http.ResponseWriter, r *http.Request) error {
	t, err := s.Engine.StopTask(r.Context(), r.PathValue("id"), "user")
	if err != nil {
		return toNotFound(err, "task")
	}
	writeJSON(w, 200, t)
	return nil
}

func (s *Server) retryTask(w http.ResponseWriter, r *http.Request) error {
	t, err := s.Engine.RetryTask(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "task")
	}
	writeJSON(w, 200, t)
	return nil
}

// stopTasks stops all open tasks of a bot, or of a batch.
func (s *Server) stopTasks(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		BotID   string `json:"botId"`
		BatchID string `json:"batchId"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.BotID == "" && in.BatchID == "" {
		return invalidErr("botId or batchId is missing")
	}
	if in.BotID != "" {
		b, err := s.Store.Bot(r.Context(), in.BotID)
		if err != nil {
			return toNotFound(err, "bot")
		}
		in.BotID = b.ID
	}
	n, err := s.Engine.StopTasks(r.Context(), store.TaskFilter{OwnerID: in.BotID, BatchID: in.BatchID}, "user")
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]int{"stopped": n})
	return nil
}

func (s *Server) deleteTask(w http.ResponseWriter, r *http.Request) error {
	if err := s.Engine.DeleteTask(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "task")
	}
	w.WriteHeader(204)
	return nil
}
