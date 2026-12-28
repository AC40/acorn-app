package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/store"
)

func AfterBackup(ctx context.Context, st *store.Store) error {
	for _, prefix := range []string{resumePrefix, againPrefix, restartPrefix, runAgainPrefix, outPrefix} {
		all, err := st.SettingsWithPrefix(ctx, prefix)
		if err != nil {
			return err
		}
		for k := range all {
			if err := st.DeleteSetting(ctx, k); err != nil {
				return err
			}
			if prefix != resumePrefix {
				continue
			}
			it, err := st.Item(ctx, strings.TrimPrefix(k, resumePrefix))
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			var d domain.ErrorData
			if json.Unmarshal(it.Data, &d) != nil || d.Recovery == nil {
				continue
			}
			d.Recovery.State, d.Recovery.ResumeAt = domain.RecoveryOpen, nil
			it.Data = domain.MustJSON(d)
			if err := st.SaveItem(ctx, &it); err != nil {
				return err
			}
		}
	}
	return nil
}
