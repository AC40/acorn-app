package channels

import (
	"context"
	"encoding/json"

	"acorn/internal/store"
)

func AfterBackup(ctx context.Context, st *store.Store) error {
	all, err := st.SettingsWithPrefix(ctx, settingPrefix)
	if err != nil {
		return err
	}
	for k, v := range all {
		var r record
		if json.Unmarshal([]byte(v), &r) != nil || r.Email == nil || r.Email.Move {
			continue
		}
		r.Email.startAnew()
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if err := st.SetSetting(ctx, k, string(b)); err != nil {
			return err
		}
	}
	return nil
}
