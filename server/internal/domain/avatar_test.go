package domain

import (
	"os"
	"regexp"
	"strconv"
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
