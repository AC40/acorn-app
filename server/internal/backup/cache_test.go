package backup

import "testing"

func TestIsCache(t *testing.T) {
	t.Parallel()
	for rel, want := range map[string]bool{
		"bots/ada/home/.cache":               true,
		"bots/ada/home/.t3/runtime":          true,
		"archive/old-1/home/.impeccable/bin": true,
		"bots/ada/home/.t3":                  false,
		"bots/ada/home/.t3/userdata":         false,
		"bots/ada/home/.impeccable":          false,
		"bots/ada/home/work/.t3/runtime":     false,
		"shared/ada/home/.cache":             false,
	} {
		if got := isCache(rel); got != want {
			t.Errorf("isCache(%q) = %v, want %v", rel, got, want)
		}
	}
}
