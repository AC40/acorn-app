package domain

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestTheAppMakesAvatarPicturesTheServerTakes(t *testing.T) {
	b, err := os.ReadFile("../../../apple/AcornKit/Sources/AcornUI/Bots/AvatarPicture.swift")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`maxBytes = (\d+) << 10\n`).FindSubmatch(b)
	if m == nil {
		t.Fatal("AvatarPicture.swift has no maxBytes")
	}
	if kb, _ := strconv.Atoi(string(m[1])); kb<<10 >= maxAvatarPicture {
		t.Errorf("the app makes pictures of up to %d KB, the server takes less than %d KB", kb, maxAvatarPicture>>10)
	}
}

func TestAColorBecomesTheThemeThatTheAppsMake(t *testing.T) {
	for hex, want := range map[string][]string{
		"#00C972": {"#00C972", "#00954E", "#94E8C4"},
		"#1084fe": {"#1084FE", "#0460C5", "#9BCBFF"},
		"#000000": {"#7E7E7E", "#5C5859", "#C9C9C9"},
		"#FFFFFF": {"#C0BDBE", "#868182", "#E5E3E4"},
		"#FFD400": {"#EFC602", "#AE8800", "#F8E795"},
		"":        nil, "#000": nil, "green": nil, "00C972": nil, "#00C972FF": nil, "#00C97\n": nil,
	} {
		if got := AvatarTheme(hex); !slices.Equal(got, want) {
			t.Errorf("%q: %q, not %q", hex, got, want)
		}
	}
	b, err := os.ReadFile("../../../apple/AcornModules/Sources/AcornTangram/TangramDrawing.swift")
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{
		"static let deep = TangramColor(0.12, 0.08, 0.09)",
		"let light = 0.3 * c.r + 0.59 * c.g + 0.11 * c.b",
		"let mid = light > 0.72 ? c.mixed(.deep, light - 0.72) : light < 0.4 ? c.mixed(.white, (0.55 - light) * 0.9) : c",
		"var dark = mid.mixed(.deep, 0.36)",
		"dark = TangramColor(dark.r + (c.r - light) * 0.18, dark.g + (c.g - light) * 0.18, dark.b + (c.b - light) * 0.18)",
		"return [mid, dark, mid.mixed(.white, 0.58)]",
	} {
		if !strings.Contains(string(b), part) {
			t.Errorf("TangramDrawing.swift has no %q: change the theme of the server and the apps together", part)
		}
	}
}
