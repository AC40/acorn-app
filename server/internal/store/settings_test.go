package store

import (
	"context"
	"maps"
	"testing"
)

func TestSettingsWithPrefix(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	for _, k := range []string{"tür:1", "tür:2", "tur:3", "xtür:4", "a%b", "aXb"} {
		if err := s.SetSetting(ctx, k, "v"+k); err != nil {
			t.Fatal(err)
		}
	}
	for prefix, want := range map[string]map[string]string{
		"tür:": {"tür:1": "vtür:1", "tür:2": "vtür:2"},
		"a%":   {"a%b": "va%b"},
		"none": {},
	} {
		if got, err := s.SettingsWithPrefix(ctx, prefix); err != nil || !maps.Equal(got, want) {
			t.Errorf("%q: %v %v", prefix, got, err)
		}
	}
}

func TestSeveralSettingsAreStoredTogether(t *testing.T) {
	s, ctx := openTest(t), context.Background()
	values := map[string]string{"plain": "a", "ntfy_token": "secret"}
	if err := s.SetSettings(ctx, values); err != nil {
		t.Fatal(err)
	}
	if raw, _ := s.Setting(ctx, "ntfy_token"); raw == "" || raw == "secret" {
		t.Errorf("stored as %q", raw)
	}
	if v, err := s.OpenSetting(ctx, "ntfy_token"); v != "secret" || err != nil {
		t.Errorf("%q %v", v, err)
	}
	if _, err := s.DB().Exec(`CREATE TRIGGER full BEFORE UPDATE ON settings WHEN new.key = 'ntfy_token' BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSettings(ctx, map[string]string{"plain": "b", "ntfy_token": "x"}); err == nil {
		t.Error("the error is lost")
	}
	if v, _ := s.Setting(ctx, "plain"); v != "a" {
		t.Errorf("half of it was stored: %q", v)
	}
}

func TestSealSettingRefusesAKeyThatARestoreDoesNotCheck(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if err := s.SealSetting(ctx, "new_secret", "x"); err == nil {
		t.Error("the setting was sealed")
	}
	if v, err := s.Setting(ctx, "new_secret"); err != nil || v != "" {
		t.Errorf("stored %q %v", v, err)
	}
}

func TestASecretSettingIsSealedByEveryWriter(t *testing.T) {
	s, ctx := openTest(t), context.Background()
	if err := s.SetSetting(ctx, "ntfy_token", "secret"); err != nil {
		t.Fatal(err)
	}
	if raw, _ := s.Setting(ctx, "ntfy_token"); raw == "" || raw == "secret" {
		t.Errorf("stored as %q", raw)
	}
	if v, err := s.OpenSetting(ctx, "ntfy_token"); v != "secret" || err != nil {
		t.Errorf("%q %v", v, err)
	}
}
