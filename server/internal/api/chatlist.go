package api

import (
	"net/http"

	"acorn/internal/domain"
	"acorn/internal/httpx"
)

func (s *Server) chatListRoutes() {
	s.device("GET /api/chat-list", s.getChatList)
	s.device("PATCH /api/chat-list/chats/{id}", s.patchChatPlace)
	s.device("PUT /api/chat-list/pins", s.putPins)
	s.device("POST /api/chat-list/sections", s.addSection)
	s.device("PATCH /api/chat-list/sections/{id}", s.patchSection)
	s.device("DELETE /api/chat-list/sections/{id}", s.deleteSection)
}

func answerList(w http.ResponseWriter, l domain.ChatList, err error, thing string) error {
	if err != nil {
		return toNotFound(err, thing)
	}
	httpx.Write(w, 200, l)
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
