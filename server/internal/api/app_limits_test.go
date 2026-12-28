package api_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"acorn/internal/api"
	"acorn/internal/backup"
	"acorn/internal/usage"
)

func TestTheAppHasTheValuesOfTheServer(t *testing.T) {
	for path, want := range map[string]string{
		"AcornKit/System/FileUpload.swift":   fmt.Sprintf("maxUploadBytes = %d << 20\n", api.MaxUpload>>20),
		"AcornUI/Settings/NewPassword.swift": fmt.Sprintf("serverMinPassword = %d\n", backup.MinPassword),
		"AcornUI/Screens/CallUsage.swift":    fmt.Sprintf("serverCallsID = %q\n", usage.CallsID),
	} {
		b, err := os.ReadFile("../../../apple/AcornKit/Sources/" + path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), want) {
			t.Errorf("%s does not have %q", path, want)
		}
	}
}
