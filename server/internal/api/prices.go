package api

import (
	"net/http"

	"acorn/internal/httpx"
)

type priceSettings struct {
	Refresh bool `json:"refresh"`
	// AsOf is the day of the prices in use.
	AsOf string `json:"asOf"`
}

// getPrices: GET /api/usage/prices
func (s *Server) getPrices(w http.ResponseWriter, r *http.Request) error {
	httpx.Write(w, 200, priceSettings{s.Usage.PriceRefresh(r.Context()), s.Usage.PricesAsOf()})
	return nil
}

// putPrices: PUT /api/usage/prices {refresh}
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
