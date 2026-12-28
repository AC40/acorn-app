package api

import (
	"net/http"

	"acorn/internal/httpx"
)

type priceSettings struct {
	Refresh bool   `json:"refresh"`
	AsOf    string `json:"asOf"`
}

func (s *Server) getPrices(w http.ResponseWriter, r *http.Request) error {
	httpx.Write(w, 200, priceSettings{s.Usage.PriceRefresh(r.Context()), s.Usage.PricesAsOf()})
	return nil
}

func (s *Server) putPrices(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Refresh bool `json:"refresh"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Usage.SetPriceRefresh(r.Context(), in.Refresh); err != nil {
		return err
	}
	return s.getPrices(w, r)
}
