package api

import (
	"net/http"

	"acorn/internal/botfile"
	"acorn/internal/httpx"
	"acorn/internal/skills"
)

const botFileType = "application/vnd.acorn.bot+zip"

// A bot as a file, to give away; and the file of somebody else, which the
// user looks at first and then takes what they want of it.
func (s *Server) botFileRoutes() {
	s.device("GET /api/bots/{id}/share", s.lookAtShare)
	s.device("POST /api/bots/{id}/share", s.shareBot)
	s.device("POST /api/bot-imports", s.openBotImport)
	s.device("POST /api/bot-imports/link", s.openBotLink)
	s.device("POST /api/bot-imports/text", s.openBotText)
	s.device("GET /api/bot-imports/{id}/page", s.botImportPage)
	s.device("POST /api/bot-imports/{id}/install", s.installBotImport)
	s.device("DELETE /api/bot-imports/{id}", s.closeBotImport)
}

func (s *Server) lookAtShare(w http.ResponseWriter, r *http.Request) error {
	out, err := s.BotFiles.Look(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	httpx.Write(w, 200, out)
	return nil
}

func (s *Server) shareBot(w http.ResponseWriter, r *http.Request) error {
	var in botfile.Choice
	if err := decode(r, &in); err != nil {
		return err
	}
	data, name, err := s.BotFiles.Export(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return toNotFound(err, "bot")
	}
	w.Header().Set("Content-Type", botFileType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	_, _ = w.Write(data)
	return nil
}

func (s *Server) openBotImport(w http.ResponseWriter, r *http.Request) error {
	data, err := readBody(r, skills.MaxArchive)
	if err != nil {
		return tooLarge(err, httpx.Err(413, "too_large", "This file is too large for a bot.", "Ask for a file with fewer skills or pages."))
	}
	out, err := s.BotFiles.Offer(r.Context(), data)
	if err != nil {
		return err
	}
	httpx.Write(w, 201, out)
	return nil
}

// openBotLink reads a bot from an address: a page of the Grok marketplace or
// a Hermes agent on GitHub.
func (s *Server) openBotLink(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		URL string `json:"url"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	out, err := s.BotFiles.OfferLink(r.Context(), in.URL)
	if err != nil {
		return err
	}
	httpx.Write(w, 201, out)
	return nil
}

// openBotText reads what a bot said about itself.
func (s *Server) openBotText(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Text string `json:"text"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	out, err := s.BotFiles.OfferText(r.Context(), in.Text)
	if err != nil {
		return err
	}
	httpx.Write(w, 201, out)
	return nil
}

func (s *Server) botImportPage(w http.ResponseWriter, r *http.Request) error {
	text, err := s.BotFiles.PageText(r.PathValue("id"), r.URL.Query().Get("name"))
	if err != nil {
		return err
	}
	httpx.Write(w, 200, map[string]string{"text": text})
	return nil
}

func (s *Server) installBotImport(w http.ResponseWriter, r *http.Request) error {
	var in botfile.Install
	if err := decode(r, &in); err != nil {
		return err
	}
	b, err := s.BotFiles.Install(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return err
	}
	httpx.Write(w, 201, b)
	return nil
}

func (s *Server) closeBotImport(w http.ResponseWriter, r *http.Request) error {
	s.BotFiles.Forget(r.PathValue("id"))
	w.WriteHeader(204)
	return nil
}
