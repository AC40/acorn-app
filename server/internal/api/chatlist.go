package api

import (
	"errors"
	"net/http"
	"time"

	"acorn/internal/bots"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

func (s *Server) chatListRoutes() {
	s.device("GET /api/chat-list", s.getChatList)
	s.device("PATCH /api/chat-list/chats/{id}", s.patchChatPlace)
	s.device("PUT /api/chat-list/pins", s.putPins)
	s.device("POST /api/chat-list/sections", s.addSection)
	s.device("PATCH /api/chat-list/sections/{id}", s.patchSection)
	s.device("DELETE /api/chat-list/sections/{id}", s.deleteSection)
	s.device("GET /api/items/{id}", s.getItem)
	s.device("POST /api/threads/{id}/unread", s.markUnread)
	s.device("POST /api/bots/{id}/duplicate", s.duplicateBot)
	s.device("GET /api/deleted", s.listDeleted)
	s.device("POST /api/deleted/{kind}/{id}/restore", s.restoreDeleted)
	s.device("DELETE /api/deleted/{kind}/{id}", s.purgeDeleted)
	s.device("POST /api/notifications/unread", s.unreadNotifications)
	s.device("POST /api/notifications/{id}/snooze", s.snoozeNotification)
	s.device("DELETE /api/notifications/{id}", s.deleteNotification)
}

func answerList(w http.ResponseWriter, l domain.ChatList, err error, thing string) error {
	if err != nil {
		return toNotFound(err, thing)
	}
	writeJSON(w, 200, l)
	return nil
}

func (s *Server) getChatList(w http.ResponseWriter, r *http.Request) error {
	l, err := s.ChatList.Get(r.Context())
	return answerList(w, l, err, "list")
}

func (s *Server) patchChatPlace(w http.ResponseWriter, r *http.Request) error {
	var in domain.ChatPlaceInput
	if err := decode(r, &in); err != nil {
		return err
	}
	l, err := s.ChatList.SetChat(r.Context(), r.PathValue("id"), in)
	return answerList(w, l, err, "chat")
}

func (s *Server) putPins(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		IDs []string `json:"ids"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.IDs == nil {
		return invalidErr("ids is missing")
	}
	l, err := s.ChatList.SetPins(r.Context(), in.IDs)
	return answerList(w, l, err, "chat")
}

func (s *Server) addSection(w http.ResponseWriter, r *http.Request) error {
	var in domain.ChatSectionInput
	if err := decode(r, &in); err != nil {
		return err
	}
	l, err := s.ChatList.AddSection(r.Context(), in)
	return answerList(w, l, err, "section")
}

func (s *Server) patchSection(w http.ResponseWriter, r *http.Request) error {
	var in domain.ChatSectionInput
	if err := decode(r, &in); err != nil {
		return err
	}
	l, err := s.ChatList.UpdateSection(r.Context(), r.PathValue("id"), in)
	return answerList(w, l, err, "section")
}

func (s *Server) deleteSection(w http.ResponseWriter, r *http.Request) error {
	l, err := s.ChatList.DeleteSection(r.Context(), r.PathValue("id"))
	return answerList(w, l, err, "section")
}

// getItem answers one item, so that a note can open its exact message: the
// note knows the item, but not its thread or place.
func (s *Server) getItem(w http.ResponseWriter, r *http.Request) error {
	it, err := s.Store.Item(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "message")
	}
	writeJSON(w, 200, it)
	return nil
}

func (s *Server) markUnread(w http.ResponseWriter, r *http.Request) error {
	o, err := s.threadOwner(r)
	if err != nil {
		return err
	}
	ok, err := s.Store.MarkUnread(r.Context(), o.threadID())
	if err != nil {
		return err
	}
	if !ok {
		return errf(409, "nothing_to_mark", "There is no message here to mark as unread.", "A bot has to write something first.")
	}
	s.publishOwner(r, o)
	w.WriteHeader(204)
	return nil
}

func (s *Server) duplicateBot(w http.ResponseWriter, r *http.Request) error {
	var in bots.DuplicateInput
	if err := decode(r, &in); err != nil {
		return err
	}
	b, err := s.Bots.Duplicate(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return toNotFound(err, "bot")
	}
	writeJSON(w, 201, b)
	return nil
}

func (s *Server) listDeleted(w http.ResponseWriter, r *http.Request) error {
	ds, err := s.Trash.List(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, ds)
	return nil
}

func (s *Server) restoreDeleted(w http.ResponseWriter, r *http.Request) error {
	kind := r.PathValue("kind")
	res, err := s.Trash.Restore(r.Context(), kind, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		return errf(404, "not_found", "That cannot be brought back any more.", "It was restored already or is gone for good.")
	}
	if errors.Is(err, store.ErrConflict) && kind == domain.DeletedSecret {
		return errf(409, "conflict", "There is a new secret with the same name.", "Rename or delete the new one, then undo again.")
	}
	if err != nil {
		return err
	}
	if kind == domain.DeletedMemory {
		if m, err := s.Memory.Get(r.Context(), r.PathValue("id")); err == nil {
			s.Memory.UserChanged(r.Context(), domain.Memory{}, m)
		}
	}
	writeJSON(w, 200, res)
	return nil
}

func (s *Server) purgeDeleted(w http.ResponseWriter, r *http.Request) error {
	if err := s.Trash.Purge(r.Context(), r.PathValue("kind"), r.PathValue("id")); err != nil {
		return toNotFound(err, "deleted item")
	}
	w.WriteHeader(204)
	return nil
}

// --- inbox notes ---

func (s *Server) unreadNotifications(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		IDs []string `json:"ids"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Store.MarkNotificationsUnread(r.Context(), in.IDs); err != nil {
		return err
	}
	s.publishNotes(r, in.IDs)
	w.WriteHeader(204)
	return nil
}

// publishNotes tells the other devices about changed notes.
func (s *Server) publishNotes(r *http.Request, ids []string) {
	for _, id := range ids {
		if n, err := s.Store.Notification(r.Context(), id); err == nil {
			s.Bus.Publish(events.TypeNotificationUpdated, n)
		}
	}
}

func (s *Server) snoozeNotification(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Until *time.Time `json:"until"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	n, err := s.ChatList.SnoozeNotification(r.Context(), r.PathValue("id"), in.Until)
	if err != nil {
		return toNotFound(err, "notification")
	}
	writeJSON(w, 200, n)
	return nil
}

func (s *Server) deleteNotification(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if err := s.Store.DeleteNotification(r.Context(), id); err != nil {
		return toNotFound(err, "notification")
	}
	s.Bus.Publish(events.TypeNotificationDeleted, map[string]string{"id": id})
	s.Bus.Publish(events.TypeDeletedChanged, struct{}{})
	w.WriteHeader(204)
	return nil
}
