package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"github.com/emersion/go-imap/client"
)

// Mail arrives while Acorn reads its folders, so the race detector must have
// nothing to say here. A sent mail does not land in the inbox.
func TestMailArrivesWhileItIsRead(t *testing.T) {
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = free.Close()
	h, err := startMailHost(free.Addr().(*net.TCPAddr).Port, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Stop()
	if err := h.Box("r1"); err != nil {
		t.Fatal(err)
	}
	ca, err := os.ReadFile(h.CA)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca)
	c, err := client.DialTLS(free.Addr().String(), &tls.Config{RootCAs: roots})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Terminate()
	if err := c.Login("user", "r2"); err == nil {
		t.Error("the mailbox of a run that does not exist opens")
	}
	if err := c.Login("user", "r1"); err != nil {
		t.Fatal(err)
	}
	put := make(chan error, 1)
	go func() {
		for i := range 40 {
			if err := h.Put("r1", macMail{ID: fmt.Sprint(i), At: macDay, Text: "Hello", Sent: i%4 == 0}); err != nil {
				put <- err
				return
			}
			time.Sleep(time.Millisecond)
		}
		put <- nil
	}()
	for done := false; !done; {
		select {
		case err := <-put:
			if err != nil {
				t.Fatal(err)
			}
			done = true
		default:
			if _, err := c.Select("INBOX", false); err != nil {
				t.Fatal(err)
			}
		}
	}
	for box, want := range map[string]uint32{"INBOX": 30, "Sent": 10} {
		st, err := c.Select(box, true)
		if err != nil {
			t.Fatal(err)
		}
		if st.Messages != want || st.UidNext != want+1 {
			t.Errorf("%s: %d mails, next %d, want %d", box, st.Messages, st.UidNext, want)
		}
	}
}
