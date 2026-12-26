package domain

import (
	"encoding/json"
	"testing"
)

// The apps show the source of work as text and know no fields of it.
func TestAWorkSourceIsTextForTheApps(t *testing.T) {
	for want, w := range map[string]WorkItem{
		`"chat" null`: {Source: WorkSource{By: WorkByChat}},
		`"a chat with the user, with details that can be from others" "user"`: {Source: WorkSource{By: WorkByChatFacts}, ClaimFrom: WorkSource{By: WorkByUser}},
		`"Email from a@x.test, b@y.test" "Email"`:                             {Source: WorkSource{By: WorkByOthers, Senders: []string{"a@x.test", "b@y.test"}}, ClaimFrom: WorkSource{By: WorkByOthers, Label: "Email"}},
	} {
		b, err := json.Marshal(w)
		if err != nil {
			t.Fatal(err)
		}
		got := struct{ Source, ClaimFrom json.RawMessage }{ClaimFrom: json.RawMessage("null")}
		if err := json.Unmarshal(b, &got); err != nil || string(got.Source)+" "+string(got.ClaimFrom) != want {
			t.Errorf("%s, want %s", b, want)
		}
	}
}
