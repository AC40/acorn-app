package mailbox

import (
	"io"
	"strings"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-message/mail"
)

type netAddr = mail.Address

func nopBody(s string) io.ReadCloser { return io.NopCloser(strings.NewReader(s)) }

func newCrit() *imap.SearchCriteria { return imap.NewSearchCriteria() }
