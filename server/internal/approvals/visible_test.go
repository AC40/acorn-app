package approvals

import "testing"

func TestVisible(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"rm\u200b x\u202e":            `rm\u{200B} x\u{202E}`,
		"a\U000E0041\u034f\U000F0001": `a\u{E0041}\u{034F}\u{F0001}`,
		"rm log1\ufe0f":               `rm log1\u{FE0F}`,
		"😀\ufe0f\ufe0f\u200d\ufe0f":   "😀\ufe0f" + `\u{FE0F}\u{200D}\u{FE0F}`,
		"😀\u200d":                     `😀\u{200D}`,
		"نمی\u200cخواهم":              `نمی\u{200C}خواهم`,
	} {
		if got := Visible(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	for _, plain := range []string{"", "a\tb\n", "broken \xff", "❤\ufe0f\u200d🔥 👩🏽\u200d💻 1\ufe0f⃣ #\ufe0f⃣ ©\ufe0f ℹ\ufe0f ⚠\ufe0f"} {
		if got := Visible(plain); got != plain {
			t.Errorf("%q: %q", plain, got)
		}
	}
}
