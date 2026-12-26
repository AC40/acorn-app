package meetings

import (
	"testing"

	"acorn/internal/domain"
)

func TestLinks(t *testing.T) {
	for raw, want := range map[string]string{
		"https://meet.google.com/abc-defg-hij":    "meet",
		"meet.google.com/abc-defg-hij?authuser=0": "meet",
		"https://meet.google.com/landing":         "",
		"https://meet.google.com/":                "",
		"https://teams.microsoft.com/l/meetup-join/19%3ameeting_x%40thread.v2/0?context=%7b%22Tid%22%3a%22a%22%7d": "teams",
		"https://teams.live.com/meet/9312345678901?p=abc":                                                          "teams",
		"https://teams.microsoft.com/v2/":                                                                          "",
		"https://us05web.zoom.us/j/84512345678?pwd=abc.1":                                                          "zoom",
		"https://zoom.us/pricing":                                                                                  "",
		"https://acme.webex.com/meet/jo":                                                                           "webex",
		"https://app.cal.com/video/abc123":                                                                         "cal",
		"https://cal.com/jo/30min":                                                                                 "",
		"https://evil.example/meet.google.com/abc-defg-hij":                                                        "",
		"https://meet.google.com.evil.example/abc-defg-hij":                                                        "",
		"https://notzoom.us/j/123":                                                                                 "",
		"https://acme.daily.co/room":                                                                               "other",
		"ftp://meet.google.com/abc-defg-hij":                                                                       "",
	} {
		l, ok := ParseLink(raw)
		if ok != (want != "") || l.Platform != want {
			t.Errorf("%s: %+v %v, want %q", raw, l, ok, want)
		}
	}
}

func TestFindLink(t *testing.T) {
	l, ok := FindLink("Room 4", "Agenda\nRecording at https://app.cal.com/video/xyz.\nJoin: <https://teams.microsoft.com/l/meetup-join/19%3ameeting_x/0?context=%7b%7d>")
	if !ok || l.Platform != "teams" || l.URL != "https://teams.microsoft.com/l/meetup-join/19%3ameeting_x/0?context=%7b%7d" {
		t.Fatalf("%+v %v", l, ok)
	}
	l, ok = FindLink("https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Fmeet.google.com%2Fabc-defg-hij&data=05")
	if !ok || l.Platform != "meet" {
		t.Fatalf("%+v %v", l, ok)
	}
	if _, ok := FindLink("see https://example.com and call me"); ok {
		t.Fatal("found a call where there is none")
	}
}

func TestACallAtAnotherServiceHasAPlainTitle(t *testing.T) {
	t.Parallel()
	if got := defaultTitle(domain.PlatformOther); got != "Call" {
		t.Fatal(got)
	}
	if got := defaultTitle(domain.PlatformMeet); got != "Google Meet call" {
		t.Fatal(got)
	}
}
