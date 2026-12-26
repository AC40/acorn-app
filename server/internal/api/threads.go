package api

import (
	"errors"
	"net/http"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/httpx"
	"acorn/internal/store"
)

func (s *Server) threadRoutes() {
	s.device("GET /api/threads/{id}/items", s.listItems)
	s.device("GET /api/threads/{id}/export", s.exportThread)
	s.device("POST /api/threads/{id}/export", s.exportThread)
	s.device("POST /api/threads/{id}/messages", s.postMessage)
	s.device("POST /api/threads/{id}/cancel", s.cancelTurn)
	s.device("POST /api/threads/{id}/read", s.markRead)
	s.device("DELETE /api/threads/{id}/queue/{itemId}", s.removeQueued)
	s.device("PATCH /api/threads/{id}/queue/{itemId}", s.editQueued)
	s.device("POST /api/threads/{id}/queue/{itemId}/send-now", s.sendQueuedNow)
	s.device("POST /api/threads/{id}/queue/{itemId}/steer", s.steerQueued)
	s.device("PUT /api/threads/{id}/queue", s.reorderQueue)
	s.device("GET /api/search", s.search)
	s.device("GET /api/items/{id}", s.getItem)
	s.device("POST /api/threads/{id}/unread", s.markUnread)
	s.device("POST /api/items/{id}/reactions", s.react)
	s.device("DELETE /api/items/{id}/reactions", s.react)
}

func (s *Server) thread(r *http.Request) (thread, error) {
	return s.threadByID(r.Context(), r.PathValue("id"))
}

func (s *Server) queueOwner(r *http.Request) (domain.Bot, error) {
	th, err := s.thread(r)
	if err != nil {
		return domain.Bot{}, err
	}
	return th.queueOwner()
}

func (s *Server) listItems(w http.ResponseWriter, r *http.Request) error {
	th, err := s.thread(r)
	if err != nil {
		return err
	}
	before, err := queryInt(r, "before", 0, 0)
	if err != nil {
		return err
	}
	after, err := queryInt(r, "after", 0, 0)
	if err != nil {
		return err
	}
	limit, err := queryInt(r, "limit", 0, 0)
	if err != nil {
		return err
	}
	items, more, err := s.Store.ListItems(r.Context(), th.id(), int64(before), int64(after), limit)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, map[string]any{"items": items, "hasMore": more})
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

// messageInput checks the body and fills in the attachments from the uploads.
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

// checkUploads makes sure that attachments are real uploads and fills in
// what the client left out.
func (s *Server) checkUploads(r *http.Request, atts []domain.AttachmentRef) error {
	for i, a := range atts {
		up, err := s.Store.Upload(r.Context(), a.ID)
		if errors.Is(err, store.ErrNotFound) {
			return invalidErr("attachment " + a.ID + " was not uploaded")
		}
		if err != nil {
			return err
		}
		atts[i] = up.AttachmentRef
	}
	return nil
}

func (s *Server) postMessage(w http.ResponseWriter, r *http.Request) error {
	th, err := s.thread(r)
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
	it, err := th.send(r.Context(), m, in.Deliver)
	if err != nil {
		return err
	}
	httpx.Write(w, 201, it)
	return nil
}

// queueErr says why a queued message could not be changed.
func queueErr(err error, tooLate string) error {
	switch {
	case errors.Is(err, engine.ErrNotQueued):
		return httpx.Err(409, "not_queued", tooLate, "The bot already started on it. Send a new message instead.")
	case errors.Is(err, engine.ErrCannotSteer):
		return httpx.Err(409, "cannot_steer", "This bot cannot take a message while it works.",
			"Leave it in the queue, or use Send now to stop the turn and send it.")
	case errors.Is(err, engine.ErrSteerNotReady):
		return httpx.Err(409, "steer_not_ready", "The bot is still starting its turn.", "Try again in a moment.")
	}
	return err
}

func (s *Server) editQueued(w http.ResponseWriter, r *http.Request) error {
	b, err := s.queueOwner(r)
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
	httpx.Write(w, 200, it)
	return nil
}

func (s *Server) sendQueuedNow(w http.ResponseWriter, r *http.Request) error {
	b, err := s.queueOwner(r)
	if err != nil {
		return err
	}
	stopped, err := s.Engine.SendQueuedNow(r.Context(), domain.ChatSession(b.ID), r.PathValue("itemId"))
	if err != nil {
		return queueErr(err, "This message is no longer waiting.")
	}
	httpx.Write(w, 200, map[string]any{"stopped": stopped})
	return nil
}

func (s *Server) steerQueued(w http.ResponseWriter, r *http.Request) error {
	b, err := s.queueOwner(r)
	if err != nil {
		return err
	}
	it, outcome, err := s.Engine.SteerQueued(r.Context(), domain.ChatSession(b.ID), r.PathValue("itemId"))
	if err != nil {
		return queueErr(err, "This message is no longer waiting.")
	}
	httpx.Write(w, 200, map[string]any{"outcome": outcome, "item": it})
	return nil
}

func (s *Server) reorderQueue(w http.ResponseWriter, r *http.Request) error {
	b, err := s.queueOwner(r)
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
	httpx.Write(w, 200, map[string]any{"queue": q})
	return nil
}

func (s *Server) cancelTurn(w http.ResponseWriter, r *http.Request) error {
	th, err := s.thread(r)
	if err != nil {
		return err
	}
	cancelled, err := th.cancel(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, map[string]bool{"cancelled": cancelled})
	return nil
}

func (s *Server) markRead(w http.ResponseWriter, r *http.Request) error {
	th, err := s.thread(r)
	if err != nil {
		return err
	}
	var in struct {
		Seq int64 `json:"seq"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Store.MarkRead(r.Context(), th.id(), in.Seq); err != nil {
		return err
	}
	th.changed(r.Context())
	w.WriteHeader(204)
	return nil
}

func (s *Server) markUnread(w http.ResponseWriter, r *http.Request) error {
	th, err := s.thread(r)
	if err != nil {
		return err
	}
	ok, err := s.Store.MarkUnread(r.Context(), th.id())
	if err != nil {
		return err
	}
	if !ok {
		return httpx.Err(409, "nothing_to_mark", "There is no message here to mark as unread.", "A bot has to write something first.")
	}
	th.changed(r.Context())
	w.WriteHeader(204)
	return nil
}

func (s *Server) removeQueued(w http.ResponseWriter, r *http.Request) error {
	th, err := s.thread(r)
	if err != nil {
		return err
	}
	if err := th.removeQueued(r.Context(), r.PathValue("itemId")); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// getItem answers one item, so that a note can open its exact message: the
// note knows the item, but not its thread or place.
func (s *Server) getItem(w http.ResponseWriter, r *http.Request) error {
	it, err := s.Store.Item(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "message")
	}
	httpx.Write(w, 200, it)
	return nil
}

// react answers POST /api/items/{id}/reactions {emoji} (adds the user's
// reaction) and DELETE /api/items/{id}/reactions?emoji= (removes it).
func (s *Server) react(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Emoji string `json:"emoji"`
	}
	if err := decodeOptional(r, &in); err != nil {
		return err
	}
	if in.Emoji == "" {
		in.Emoji = r.URL.Query().Get("emoji")
	}
	it, err := s.Engine.Writer.React(r.Context(), r.PathValue("id"), domain.Author{Type: domain.AuthorUser}, in.Emoji,
		r.Method == http.MethodPost, false)
	if err != nil {
		return toNotFound(err, "message")
	}
	httpx.Write(w, 200, it)
	return nil
}
