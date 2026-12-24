package channels

import (
	"context"
	"encoding/json"

	"acorn/internal/store"
)

// AfterBackup lets mail channels start again from now after the server went
// back to a backup. Without it a bot would answer every mail that came in
// since the backup a second time.
func AfterBackup(ctx context.Context, st *store.Store) error {
	all, err := st.SettingsWithPrefix(ctx, settingPrefix)
	if err != nil {
		return err
	}
	for k, v := range all {
		var r record
		if json.Unmarshal([]byte(v), &r) != nil || r.Email == nil || r.Email.Move {
			// With "move", what still lies in the folder was not answered yet.
			continue
		}
		e := r.Email
		e.Primed, e.Watermark, e.Seen, e.MovedAtStart = false, 0, nil, nil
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
