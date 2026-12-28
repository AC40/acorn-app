package usage

import (
	"context"

	"acorn/internal/store"
)

const pricesOffKey = "model_prices_off"

func PriceRefresh(ctx context.Context, st *store.Store) bool {
	v, err := st.Setting(ctx, pricesOffKey)
	return err == nil && v == ""
}

func (s *Service) PriceRefresh(ctx context.Context) bool { return PriceRefresh(ctx, s.st) }

func (s *Service) SetPriceRefresh(ctx context.Context, on bool) error {
	off := "1"
	if on {
		off = ""
	}
	return s.st.SetSetting(ctx, pricesOffKey, off)
}
