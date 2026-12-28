package channels

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTelegramErrorsHideTheToken(t *testing.T) {
	t.Parallel()
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/file/") {
			panic(http.ErrAbortHandler)
		}
		fmt.Fprint(w, `{"ok":true,"result":{"file_path":"a.txt"}}`)
	}))
	defer files.Close()
	for name, c := range map[string]*tgClient{
		"no connection":   {http: http.DefaultClient, base: "http://127.0.0.1:1", token: "1:SECRET"},
		"a broken answer": {http: http.DefaultClient, base: files.URL, token: "1:SECRET"},
		"a broken token":  {http: http.DefaultClient, base: files.URL, token: "1:SECRET%zz"},
	} {
		_, _, err := c.download(context.Background(), "f")
		if err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: download: %v", name, err)
		}
		if err := c.call(context.Background(), "getMe", nil, nil); err != nil && strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: call: %v", name, err)
		}
	}
}

func TestZohoErrorsHideTheQuery(t *testing.T) {
	t.Parallel()
	refused := errors.New("refused")
	err := stripQuery(fmt.Errorf("sign in: %w", &url.Error{Op: "Get", URL: "https://zoho.test/token?code=SECRET", Err: refused}))
	if strings.Contains(err.Error(), "SECRET") || !strings.Contains(err.Error(), "https://zoho.test/token") || !errors.Is(err, refused) {
		t.Error(err)
	}
}

func TestSlackSocketAddressPrintsWithoutItsTicket(t *testing.T) {
	t.Parallel()
	if s := fmt.Sprintf("%v %+v", ticketURL{"wss://slack.test/link?ticket=SECRET"}, ticketURL{"wss://slack.test/link?ticket=SECRET"}); strings.Contains(s, "SECRET") {
		t.Error(s)
	}
}

func TestOnlyAMessageTelegramCannotHaveIsSentAgain(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		err   error
		again bool
		wait  time.Duration
	}{
		"too many":          {&tgError{Code: 429, RetryAfter: 7}, true, 7 * time.Second},
		"far too many":      {&tgError{Code: 429, RetryAfter: 600}, false, 10 * time.Minute},
		"a fault there":     {&tgError{Code: 502}, true, time.Second},
		"refused":           {&tgError{Code: 400}, false, time.Second},
		"no such name":      {&url.Error{Err: &net.DNSError{Err: "no such host"}}, true, time.Second},
		"no connection":     {&url.Error{Err: &net.OpError{Op: "dial", Err: errors.New("refused")}}, true, time.Second},
		"broke after it":    {&url.Error{Err: &net.OpError{Op: "read", Err: errors.New("reset")}}, false, time.Second},
		"no answer in time": {&url.Error{Err: context.DeadlineExceeded}, false, time.Second},
	} {
		if wait, again := retryIfNotDelivered(c.err, time.Second); again != c.again || wait != c.wait {
			t.Errorf("%s: %v after %s", name, again, wait)
		}
	}
}
