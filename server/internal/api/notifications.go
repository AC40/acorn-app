package api

import (
	"net/http"
	"time"

	"acorn/internal/events"
	"acorn/internal/httpx"
)

func (s *Server) notificationRoutes() {
	s.device("GET /api/notifications", s.listNotifications)
	s.device("POST /api/notifications/read", s.readNotifications)
	s.device("POST /api/notifications/unread", s.unreadNotifications)
	s.device("POST /api/notifications/{id}/snooze", s.snoozeNotification)
	s.device("DELETE /api/notifications/{id}", s.deleteNotification)
}

func (s *Server) listNotifications(w http.ResponseWriter, r *http.Request) error {
	ns, err := s.Store.Notifications(r.Context(), 200)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, ns)
	return nil
}

func (s *Server) readNotifications(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		IDs []string `json:"ids"`
		All bool     `json:"all"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	changed, err := s.Store.MarkNotificationsRead(r.Context(), in.IDs, in.All)
	if err != nil {
		return err
	}
	s.publishNotes(r, changed)
	w.WriteHeader(204)
	return nil
}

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
	if in.Until != nil && !in.Until.After(time.Now()) {
		return invalidErr("choose a time in the future")
	}
	n, err := s.Notify.Snooze(r.Context(), r.PathValue("id"), in.Until)
	if err != nil {
		return toNotFound(err, "notification")
	}
	httpx.Write(w, 200, n)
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
