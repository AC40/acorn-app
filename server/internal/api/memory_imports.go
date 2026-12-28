package api

import (
	"context"
	"net/http"
	"time"

	"acorn/internal/botfile"
	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/memory"
	"acorn/internal/runtime"
)

func (s *Server) readMemoryImport(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Text   string  `json:"text"`
		BotID  *string `json:"botId"`
		SortBy string  `json:"sortBy"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	owner, err := s.botID(r.Context(), domain.Deref(in.BotID))
	if err != nil {
		return err
	}
	var out memory.ImportList
	if in.SortBy == "" {
		out, err = s.Memory.ReadImport(r.Context(), owner, in.Text, botfile.HoldsSecret)
	} else {
		by, berr := s.botID(r.Context(), in.SortBy)
		if berr != nil {
			return berr
		}
		out, err = s.Memory.SortImport(r.Context(), owner, in.Text, botfile.HoldsSecret, func(ctx context.Context, system, prompt string) (string, error) {
			ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
			defer cancel()
			return s.Engine.AskBare(ctx, by, system, prompt, runtime.UseImport)
		})
	}
	if err != nil {
		return err
	}
	httpx.Write(w, 200, out)
	return nil
}

func (s *Server) saveMemoryImport(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		BotID *string             `json:"botId"`
		Items []memory.ImportItem `json:"items"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	owner, err := s.botID(r.Context(), domain.Deref(in.BotID))
	if err != nil {
		return err
	}
	list, err := s.Memory.SaveImport(r.Context(), owner, in.Items)
	if err != nil {
		return err
	}
	httpx.Write(w, 201, list)
	return nil
}
