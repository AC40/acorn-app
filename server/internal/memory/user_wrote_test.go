package memory

import (
	"testing"

	"acorn/internal/domain"
)

func TestOnlyTheUsersOwnWordsCountAsWritten(t *testing.T) {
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
