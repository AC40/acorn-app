package bots

import (
	"slices"
	"testing"

	"acorn/internal/domain"
)

func TestNewPermissionsCheckTheOpenConnections(t *testing.T) {
	f := setup(t)
	b := f.bot(t, "Ada")
	role := "Research"
	if _, err := f.Update(t.Context(), b.ID, domain.BotInput{Role: &role}); err != nil || f.eng.checked != nil {
		t.Fatalf("a new role: %v %v", f.eng.checked, err)
	}
	p := b.Permissions
	p.Internet = domain.InternetOff
	if _, err := f.Update(t.Context(), b.Handle, domain.BotInput{Permissions: &p}); err != nil || !slices.Equal(f.eng.checked, []domain.InternetMode{domain.InternetOff}) {
		t.Fatalf("no internet: %v %v", f.eng.checked, err)
	}
	if _, err := f.st.DB().Exec(`ALTER TABLE instruction_versions RENAME TO instruction_versions_away`); err != nil {
		t.Fatal(err)
	}
	f.eng.checked = nil
	text := "Read the news."
	if _, err := f.Update(t.Context(), b.ID, domain.BotInput{Permissions: &p, Instructions: &text}); err == nil || len(f.eng.checked) != 1 {
		t.Fatalf("a fault after the change: %v %v", f.eng.checked, err)
	}
}
