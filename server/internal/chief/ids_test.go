package chief

import "testing"

func TestIdsStayOut(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"Bring it today. (Work-ID 01MG3MNJ3VMAA82RAEW1Y9EEDW) She waits.": "Bring it today. She waits.",
		"Bring it [01MG3MNJ3VMAA82RAEW1Y9EEDW].":                          "Bring it.",
		"Order (ID 4711) and 0155 0142 stay.":                             "Order (ID 4711) and 0155 0142 stay.",
	} {
		if got := idRE.ReplaceAllString(in, ""); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
