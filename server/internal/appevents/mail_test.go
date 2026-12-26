package appevents

import (
	"testing"

	"acorn/internal/domain"
)

func TestMailFilters(t *testing.T) {
	e := Mail{ID: "1", From: "Anna Lee <anna@example.com>", To: []string{"me@home.org"}, Subject: "Your Invoice 7", Folder: "INBOX", Attachments: []string{"a.pdf"}}.Event()
	for _, f := range []domain.Filter{{Field: "from", Values: []string{"ANNA@example.com"}}, {Field: "from", Values: []string{"example.com"}}, {Field: "from", Values: []string{"Anna Lee"}},
		{Field: "subject", Op: domain.OpContains, Values: []string{"receipt", "invoice"}}, {Field: "to", Op: domain.OpNot, Values: []string{"team@home.org"}}, {Field: "folder", Values: []string{"Inbox"}}} {
		if !e.Matches([]string{"message.received"}, []domain.Filter{f}) {
			t.Errorf("%+v must hold", f)
		}
	}
	if e.Matches(nil, []domain.Filter{{Field: "from", Values: []string{"ample.com"}}}) || e.Text != "Attachments: a.pdf" || e.Key != "mail:1" {
		t.Fatalf("event %+v", e)
	}
}
