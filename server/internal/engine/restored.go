package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// AfterBackup makes the turns of a restored database rest: work that was to
// go on by itself (after a limit, or a restart) was planned before the
// backup, and the user may have done it since. Its card keeps the button.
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
			if err := st.UpdateItem(ctx, it); err != nil {
				return err
			}
		}
	}
	return nil
}
