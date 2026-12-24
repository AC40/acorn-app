package appevents

import "testing"

func TestMailFilters(t *testing.T) {
	e := Mail{ID: "1", From: "Anna Lee <anna@example.com>", To: []string{"me@home.org"}, Subject: "Your Invoice 7", Folder: "INBOX", Attachments: []string{"a.pdf"}}.Event()
	for _, f := range []Filter{{"from", "", []string{"ANNA@example.com"}}, {"from", "", []string{"example.com"}}, {"from", "", []string{"Anna Lee"}},
		{"subject", OpContains, []string{"receipt", "invoice"}}, {"to", OpNot, []string{"team@home.org"}}, {"folder", "", []string{"Inbox"}}} {
		if !e.Matches([]string{"message.received"}, []Filter{f}) {
			t.Errorf("%+v must hold", f)
		}
	}
	if e.Matches(nil, []Filter{{"from", "", []string{"ample.com"}}}) || e.Text != "Attachments: a.pdf" || e.Key != "mail:1" {
		t.Fatalf("event %+v", e)
	}
}
