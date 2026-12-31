package mailaccounts

import (
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"acorn/internal/mailbox/mailtest"
)

var oddLines = []string{
	"* EXISTS\r\n",
	"* RECENT\r\n",
	"* EXPUNGE\r\n",
	"* 1 FETCH\r\n",
	"* FETCH 1\r\n",
	"* 1 FETCH (UID 1 \"BODY][\" x)\r\n",
	"* 1 FETCH (UID 1 BODY[] {4000000000}\r\n",
	"* LIST ()\r\n",
	"* OK [\r\n",
	"* (((((\r\n",
	"+\r\n",
	"* BYE Too many connections\r\n",
}

func TestTheAccountGoesOnAfterOddLines(t *testing.T) {
	for _, moment := range []string{mailtest.InsteadOfGreeting, mailtest.AfterGreeting, "CAPABILITY", "LOGIN", "LIST", "EXAMINE", "UID SEARCH", "UID FETCH", mailtest.WhileIdle} {
		t.Run(moment, func(t *testing.T) {
			d := newDesk(t)
			u, a := d.add("me@home.test", d.ada.ID)
			d.ready(a)
			for i, line := range oddLines {
				made := d.mail.Trouble(moment, func(c net.Conn) {
					mailtest.Say(line)(c)
					if strings.Contains(line, "{") {
						c.Close()
					}
				})
				d.mail.Break()
				arrive := func() {
					u.Put("INBOX", mailtest.Mail(fmt.Sprint(i), "kim@work.test", "me@home.test", fmt.Sprint("Report ", i), "text"))
				}
				if moment != mailtest.WhileIdle {
					arrive()
				}
				select {
				case <-made:
				case <-time.After(20 * time.Second):
					t.Fatalf("%.60q was not sent", line)
				}
				if moment == mailtest.WhileIdle {
					arrive()
				}
				d.until(fmt.Sprintf("the mail after %.60q", line), func() bool { return d.mails(a) == i+1 })
			}
			d.until("a working account", func() bool { return d.s.status(a.ID).State == StateOK })
		})
	}
}
