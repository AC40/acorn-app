package api

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"acorn/internal/bots"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/files"
	"acorn/internal/tools"
)

// --- bots ---

func (s *Server) listBots(w http.ResponseWriter, r *http.Request) error {
	bs, err := s.Bots.List(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, bs)
	return nil
}

func (s *Server) createBot(w http.ResponseWriter, r *http.Request) error {
	var in domain.BotInput
	if err := decode(r, &in); err != nil {
		return err
	}
	b, err := s.Bots.Create(r.Context(), in)
	if err != nil {
		return err
	}
	writeJSON(w, 201, b)
	return nil
}

func (s *Server) getBot(w http.ResponseWriter, r *http.Request) error {
	b, err := s.Bots.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	writeJSON(w, 200, b)
	return nil
}

func (s *Server) patchBot(w http.ResponseWriter, r *http.Request) error {
	var in domain.BotInput
	if err := decode(r, &in); err != nil {
		return err
	}
	b, err := s.Bots.Update(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return toNotFound(err, "bot")
	}
	writeJSON(w, 200, b)
	return nil
}

func (s *Server) deleteBot(w http.ResponseWriter, r *http.Request) error {
	if err := s.Bots.Delete(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "bot")
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) switchBrain(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Brain *domain.Brain `json:"brain"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Brain == nil {
		return invalidErr("brain is missing")
	}
	b, err := s.Bots.SwitchBrain(r.Context(), r.PathValue("id"), *in.Brain)
	if err != nil {
		return toNotFound(err, "bot")
	}
	writeJSON(w, 200, b)
	return nil
}

func (s *Server) templates(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, 200, bots.Templates())
	return nil
}

// --- threads ---

func (s *Server) listItems(w http.ResponseWriter, r *http.Request) error {
	o, err := s.threadOwner(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	after, _ := strconv.ParseInt(q.Get("after"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	items, more, err := s.Store.ListItems(r.Context(), o.threadID(), before, after, limit)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"items": items, "hasMore": more})
	return nil
}

// messageBody is the body of a new or edited message.
type messageBody struct {
	Text        string                 `json:"text"`
	Attachments []domain.AttachmentRef `json:"attachments"`
	Voice       bool                   `json:"voice"`
	ClientID    string                 `json:"clientId"`
	Mentions    []domain.Mention       `json:"mentions"`
	ReplyTo     *struct {
		ItemID string `json:"itemId"`
		Quote  string `json:"quote"` // only this part of the message
	} `json:"replyTo"`
	Quotes []engine.QuoteInput `json:"quotes"`
	// Deliver (new messages only): "queue" (default), "steer" or "now";
	// what happens when the bot is busy.
	Deliver string `json:"deliver"`
}

// input checks the body and fills in the attachments from the uploads.
func (s *Server) messageInput(r *http.Request, in *messageBody) (engine.MessageInput, error) {
	m := engine.MessageInput{Text: in.Text, Attachments: in.Attachments, Voice: in.Voice, ClientID: in.ClientID,
		Mentions: in.Mentions, Quotes: in.Quotes}
	if m.Empty() {
		return m, invalidErr("the message is empty")
	}
	// Attachments must be real uploads; fill in what the client left out.
	if err := s.checkUploads(r, in.Attachments); err != nil {
		return engine.MessageInput{}, err
	}
	if in.ReplyTo != nil {
		if m.ReplyTo = strings.TrimSpace(in.ReplyTo.ItemID); m.ReplyTo == "" {
			return engine.MessageInput{}, invalidErr("replyTo needs an itemId")
		}
		m.ReplyQuote = in.ReplyTo.Quote
	}
	return m, nil
}

// queueBot is the bot whose queue a request changes. Group chats keep a
// queue of their own, which can only be removed from for now.
func (s *Server) queueBot(r *http.Request) (domain.Bot, error) {
	o, err := s.threadOwner(r)
	if err != nil {
		return domain.Bot{}, err
	}
	if o.task != nil {
		return domain.Bot{}, errf(409, "task_queue", "A background task reads messages at once; there is no queue to change.", "")
	}
	if o.side != nil {
		return domain.Bot{}, errf(409, "side_queue", "Waiting messages in a side question can only be removed.", "")
	}
	if o.group != nil {
		return domain.Bot{}, errf(409, "group_queue", "Waiting messages in a group can only be removed.",
			"Remove the message and send it again.")
	}
	return *o.bot, nil
}

func (s *Server) postMessage(w http.ResponseWriter, r *http.Request) error {
	o, err := s.threadOwner(r)
	if err != nil {
		return err
	}
	var in messageBody
	if err := decode(r, &in); err != nil {
		return err
	}
	switch in.Deliver {
	case "", "queue", "steer", "now":
	default:
		return invalidErr("deliver must be queue, steer or now")
	}
	m, err := s.messageInput(r, &in)
	if err != nil {
		return err
	}
	if o.task != nil {
		it, err := s.Engine.MessageTask(r.Context(), "", o.task.ID, m)
		if err != nil {
			return err
		}
		writeJSON(w, 201, it)
		return nil
	}
	if o.side != nil {
		it, err := s.Engine.MessageSide(r.Context(), o.side.ID, m)
		if err != nil {
			return err
		}
		writeJSON(w, 201, it)
		return nil
	}
	if o.group != nil {
		// A group has no steer or send now: the message waits its turn.
		it, err := s.Engine.SendGroupMessage(r.Context(), o.group.ID, m)
		if err != nil {
			return err
		}
		writeJSON(w, 201, it)
		return nil
	}
	b := *o.bot
	m.Hold = in.Deliver == "steer" || in.Deliver == "now"
	it, err := s.Engine.SendUserMessage(r.Context(), b.ID, m)
	if err != nil {
		return err
	}
	// While the bot works: steer or send at once, as asked. A steer that the
	// brain cannot take leaves the message in the queue (status queued).
	if s.Engine.CurrentTurn(b.ID) != "" {
		switch in.Deliver {
		case "steer":
			st, outcome, err := s.Engine.SteerQueued(r.Context(), b.ID, it.ID)
			if err == nil {
				it = st
			}
			if outcome != engine.SteerSteered {
				s.Engine.ReleaseMessage(b.ID, it.ID)
			}
		case "now":
			_, _ = s.Engine.SendQueuedNow(r.Context(), b.ID, it.ID)
		}
	}
	writeJSON(w, 201, it)
	return nil
}

// queueErr says why a queued message could not be changed.
func queueErr(err error, tooLate string) error {
	switch {
	case errors.Is(err, engine.ErrNotQueued):
		return errf(409, "not_queued", tooLate, "The bot already started on it. Send a new message instead.")
	case errors.Is(err, engine.ErrCannotSteer):
		return errf(409, "cannot_steer", "This bot cannot take a message while it works.",
			"Leave it in the queue, or use Send now to stop the turn and send it.")
	case errors.Is(err, engine.ErrSteerNotReady):
		return errf(409, "steer_not_ready", "The bot is still starting its turn.", "Try again in a moment.")
	}
	return err
}

func (s *Server) editQueued(w http.ResponseWriter, r *http.Request) error {
	b, err := s.queueBot(r)
	if err != nil {
		return err
	}
	var in messageBody
	if err := decode(r, &in); err != nil {
		return err
	}
	m, err := s.messageInput(r, &in)
	if err != nil {
		return err
	}
	it, err := s.Engine.EditQueued(r.Context(), b.ID, r.PathValue("itemId"), m)
	if err != nil {
		return queueErr(err, "Too late to change this message.")
	}
	writeJSON(w, 200, it)
	return nil
}

func (s *Server) sendQueuedNow(w http.ResponseWriter, r *http.Request) error {
	b, err := s.queueBot(r)
	if err != nil {
		return err
	}
	stopped, err := s.Engine.SendQueuedNow(r.Context(), b.ID, r.PathValue("itemId"))
	if err != nil {
		return queueErr(err, "This message is no longer waiting.")
	}
	writeJSON(w, 200, map[string]any{"stopped": stopped})
	return nil
}

func (s *Server) steerQueued(w http.ResponseWriter, r *http.Request) error {
	b, err := s.queueBot(r)
	if err != nil {
		return err
	}
	it, outcome, err := s.Engine.SteerQueued(r.Context(), b.ID, r.PathValue("itemId"))
	if err != nil {
		return queueErr(err, "This message is no longer waiting.")
	}
	writeJSON(w, 200, map[string]any{"outcome": outcome, "item": it})
	return nil
}

func (s *Server) reorderQueue(w http.ResponseWriter, r *http.Request) error {
	b, err := s.queueBot(r)
	if err != nil {
		return err
	}
	var in struct {
		ItemIDs []string `json:"itemIds"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	q, err := s.Engine.ReorderQueue(r.Context(), b.ID, in.ItemIDs)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"queue": q})
	return nil
}

func (s *Server) cancelTurn(w http.ResponseWriter, r *http.Request) error {
	o, err := s.threadOwner(r)
	if err != nil {
		return err
	}
	var cancelled bool
	if o.task != nil {
		t, err := s.Engine.StopTask(r.Context(), o.task.ID, "user")
		cancelled = err == nil && !o.task.Ended() && t.ID != ""
	} else if o.side != nil {
		cancelled = s.Engine.CancelSide(o.side.BotID, o.side.ID)
	} else if o.group != nil {
		cancelled = s.Engine.CancelGroup(r.Context(), o.group.ID)
	} else {
		cancelled = s.Engine.Cancel(r.Context(), o.bot.ID)
	}
	writeJSON(w, 200, map[string]bool{"cancelled": cancelled})
	return nil
}

func (s *Server) markRead(w http.ResponseWriter, r *http.Request) error {
	o, err := s.threadOwner(r)
	if err != nil {
		return err
	}
	var in struct {
		Seq int64 `json:"seq"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Store.MarkRead(r.Context(), o.threadID(), in.Seq); err != nil {
		return err
	}
	s.publishOwner(r, o)
	w.WriteHeader(204)
	return nil
}

func (s *Server) removeQueued(w http.ResponseWriter, r *http.Request) error {
	o, err := s.threadOwner(r)
	if err != nil {
		return err
	}
	if o.task != nil {
		return engine.ErrNotQueued
	}
	if o.side != nil {
		err = s.Engine.RemoveQueued(r.Context(), tools.SideSessionOf(o.side.BotID, o.side.ID), r.PathValue("itemId"))
	} else if o.group != nil {
		err = s.Engine.RemoveQueuedGroup(r.Context(), o.group.ID, r.PathValue("itemId"))
	} else {
		err = s.Engine.RemoveQueued(r.Context(), o.bot.ID, r.PathValue("itemId"))
	}
	if err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// MaxUpload is the largest accepted upload.
const MaxUpload = 100 << 20

func (s *Server) upload(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, MaxUpload+1<<20)
	f, hdr, err := r.FormFile("file")
	if err != nil {
		return errf(400, "bad_upload", "The upload could not be read.", "Send the file as multipart form field \"file\" (at most 100 MB).")
	}
	defer f.Close()
	id := domain.NewID()
	name := filepath.Base(hdr.Filename)
	if name == "." || name == "/" || name == "" {
		name = "file"
	}
	dir := filepath.Join(s.Files.UploadsDir(), id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, name)
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	size, err := io.Copy(out, io.MultiReader(strings.NewReader(string(head)), f))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.RemoveAll(dir)
		return err
	}
	mt := hdr.Header.Get("Content-Type")
	if mt == "" || mt == "application/octet-stream" {
		mt = files.MimeType(name, head)
	}
	if parsed, _, err := mime.ParseMediaType(mt); err == nil {
		mt = parsed
	}
	up := domain.Upload{AttachmentRef: domain.AttachmentRef{ID: id, Name: name, MimeType: mt, Size: size, URL: "/api/uploads/" + id},
		Path: path, CreatedAt: domain.Now()}
	if err := s.Store.CreateUpload(r.Context(), up); err != nil {
		return err
	}
	writeJSON(w, 201, up.AttachmentRef)
	return nil
}

func (s *Server) getUpload(w http.ResponseWriter, r *http.Request) error {
	up, err := s.Store.Upload(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "file")
	}
	f, err := os.Open(up.Path)
	if err != nil {
		return notFoundErr("file")
	}
	defer f.Close()
	w.Header().Set("Content-Type", up.MimeType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": up.Name}))
	http.ServeContent(w, r, up.Name, up.CreatedAt, f)
	return nil
}
