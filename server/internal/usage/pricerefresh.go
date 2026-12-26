package usage

import (
	"context"

	"acorn/internal/store"
)

// pricesOffKey is "1" when the user turned the questions for new prices off.
const pricesOffKey = "model_prices_off"

// PriceRefresh says whether Acorn may ask for new prices of models. What
// cannot be read counts as a no.
func PriceRefresh(ctx context.Context, st *store.Store) bool {
	v, err := st.Setting(ctx, pricesOffKey)
	return err == nil && v == ""
}

// PriceRefresh is what the user chose.
func (s *Service) PriceRefresh(ctx context.Context) bool { return PriceRefresh(ctx, s.st) }

// SetPriceRefresh turns it on or off.
func (s *Service) SetPriceRefresh(ctx context.Context, on bool) error {
	off := "1"
	if on {
		off = ""
	}
	return s.st.SetSetting(ctx, pricesOffKey, off)
}
