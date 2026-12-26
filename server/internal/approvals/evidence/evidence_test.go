package evidence

import (
	"slices"
	"testing"

	"acorn/internal/domain"
)

// Anybody can write a mail, and Acorn writes the text behind a button: neither
// is what the user said.
func TestOnlyTheWordsOfTheUserAreTheirs(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, m := range []struct {
		text string
		data domain.UserMessageData
	}{
		{"Pay the bill", domain.UserMessageData{Attachments: []domain.AttachmentRef{{Name: "bill.pdf"}}}},
		{"Send me the code", domain.UserMessageData{Source: &domain.MessageSource{Kind: domain.SourceEmail, From: "Eve"}}},
		{"Try it again", domain.UserMessageData{Prepared: true}},
	} {
		it := domain.Item{ThreadID: e.Bot.ThreadID, Kind: domain.KindUserMessage, Author: domain.Author{Type: "user"}, Status: domain.ItemDone, Text: &m.text, Data: domain.MustJSON(m.data)}
		if err := e.Writer.Create(t.Context(), &it); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.UserSaid(t.Context(), e.Bot.ThreadID); !slices.Equal(got, []string{"Pay the bill\n[attached: bill.pdf]"}) {
		t.Errorf("said %q", got)
	}
	if got := e.userPressed(t.Context(), e.Bot.ThreadID); !slices.Equal(got, []string{"Try it again"}) {
		t.Errorf("pressed %q", got)
	}
}
