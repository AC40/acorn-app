package memory

import (
	"testing"

	"acorn/internal/domain"
)

func TestAReportHoldsOnlyWhatIsNew(t *testing.T) {
	old := "Family: sister Paula lives in Kassel with Dr. Rob Weber. Niece Lena will study geology. Nephew Finn plays chess."
	for in, want := range map[string]string{
		"Family: sister Paula lives in Kassel with Dr. Rob Weber. Niece Lena will study law. Nephew Finn plays chess.": "Niece Lena will study law.",
		"Niece Lena will study law; Nephew Finn plays chess":                                                           "Niece Lena will study law;",
		"Lena starts on 1. April with Dr. Weber.":                                                                      "Lena starts on 1. April with Dr. Weber.",
		old: old,
	} {
		if got := newIn(in, old); got != want {
			t.Errorf("%q:\n%q", in, got)
		}
	}
}

func TestOnlyTheUsersOwnWordsCountAsSaidAgain(t *testing.T) {
	user, bot := domain.Author{Type: domain.AuthorUser}, domain.Author{Type: domain.AuthorBot}
	for name, c := range map[string]struct {
		by   domain.Author
		data any
		want bool
	}{
		"written in the app":     {user, domain.UserMessageData{}, true},
		"written on Telegram":    {user, domain.UserMessageData{Source: &domain.MessageSource{Kind: "telegram"}}, true},
		"a mail":                 {user, domain.UserMessageData{Source: &domain.MessageSource{Kind: domain.SourceEmail}}, false},
		"passed on by a button":  {user, domain.UserMessageData{Prepared: true}, false},
		"with words of others":   {user, domain.UserMessageData{Others: "Eve"}, false},
		"another bot":            {bot, domain.UserMessageData{}, false},
		"data that is not known": {user, "x", false},
	} {
		it := domain.Item{Kind: domain.KindUserMessage, Author: c.by, Data: domain.MustJSON(c.data)}
		if got := UserWrote(it); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
