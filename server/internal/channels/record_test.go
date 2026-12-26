package channels

import (
	"encoding/json"
	"testing"

	"acorn/internal/domain"
)

// What a channel stores keeps its form: a server that is updated goes on with
// the channels it has.
func TestStoredChannelsKeepTheirForm(t *testing.T) {
	for _, stored := range []string{
		`{"id":"z","kind":"email","name":"Mail","botId":"b","enabled":true,"createdAt":"2026-12-01T10:00:00Z","updatedAt":"2026-12-01T10:00:00Z","email":{"provider":"zoho",` +
			`"accountAddress":"me@x.test","botAddresses":["bot@x.test"],"matchAll":false,"watchFolder":"Inbox","folder":"Acorn","move":true,"pollSeconds":60,"allowedSenders":["a@x.test"],` +
			`"fromAddress":"bot@x.test","ownAddrs":["me@x.test"],"primed":true,"seen":["1"],"delivered":2,"skipped":1,"lastSkipped":"eve@x.test","dataCenter":"eu","clientId":"c",` +
			`"clientSecretSecret":"S","refreshTokenSecret":"R","accountId":"1","watchFolderId":"2","folderId":"3","fromBot":true,"movedAtStart":4,"watermark":5,"unmoved":["6"]}}`,
		`{"id":"t","kind":"telegram","name":"@pal","botId":"b","enabled":true,"createdAt":"2026-12-01T10:00:00Z","updatedAt":"2026-12-01T10:00:00Z","telegram":{"tokenSecret":"T",` +
			`"botUserId":1,"botUsername":"pal","botName":"Pal","chats":[{"id":7,"name":"Me","linkedAt":"2026-12-01T10:00:00Z"}],"linkCode":"abc","linkExpires":"2026-12-01T10:30:00Z",` +
			`"mirrorAll":true,"sendApprovals":true,"sendNotifications":true,"notifyAllBots":true,"offset":9}}`,
	} {
		var r record
		if err := json.Unmarshal([]byte(stored), &r); err != nil {
			t.Fatal(err)
		}
		if got := string(domain.MustJSON(r.clone())); got != stored {
			t.Errorf("%s\nwant\n%s", got, stored)
		}
	}
}
