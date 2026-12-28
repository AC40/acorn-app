package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

var zohoDCs = map[string][2]string{
	"com":    {"https://accounts.zoho.com", "https://mail.zoho.com"},
	"eu":     {"https://accounts.zoho.eu", "https://mail.zoho.eu"},
	"in":     {"https://accounts.zoho.in", "https://mail.zoho.in"},
	"com.au": {"https://accounts.zoho.com.au", "https://mail.zoho.com.au"},
	"jp":     {"https://accounts.zoho.jp", "https://mail.zoho.jp"},
	"ca":     {"https://accounts.zohocloud.ca", "https://mail.zohocloud.ca"},
	"uk":     {"https://accounts.zoho.uk", "https://mail.zoho.uk"},
	"sa":     {"https://accounts.zoho.sa", "https://mail.zoho.sa"},
}

const ZohoScopes = "ZohoMail.accounts.READ,ZohoMail.folders.ALL,ZohoMail.messages.ALL"

var errZohoSignIn = errors.New("Zoho no longer accepts the stored sign-in")

type zohoError struct {
	HTTP        int
	Description string
	ErrorCode   string
	MoreInfo    string
}

func (e *zohoError) Error() string {
	msg := "Zoho Mail: " + e.Description
	if e.MoreInfo != "" {
		msg += " (" + e.MoreInfo + ")"
	} else if e.ErrorCode != "" {
		msg += " (" + e.ErrorCode + ")"
	}
	return msg
}

type zohoClient struct {
	http                   *http.Client
	accountsURL, apiURL    string
	clientID, clientSecret string
	refreshToken           string
	token                  *zohoToken
}

type zohoToken struct {
	mu      sync.Mutex
	access  string
	expires time.Time
}

func (t *zohoToken) forget() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.access = ""
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Error        string `json:"error"`
}

func postToken(ctx context.Context, hc *http.Client, accountsURL string, form url.Values) (tokenResponse, error) {
	var tr tokenResponse
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(accountsURL, "/")+"/oauth/v2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return tr, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := hc.Do(req)
	if err != nil {
		return tr, fmt.Errorf("cannot reach Zoho: %w", stripQuery(err))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err := json.Unmarshal(raw, &tr); err != nil {
		return tr, fmt.Errorf("Zoho's sign-in server answered %s", resp.Status)
	}
	return tr, nil
}

func stripQuery(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		if u, perr := url.Parse(ue.URL); perr == nil {
			u.RawQuery = ""
			return &url.Error{Op: ue.Op, URL: u.String(), Err: ue.Err}
		}
	}
	return err
}

func exchangeGrantCode(ctx context.Context, hc *http.Client, accountsURL, clientID, clientSecret, code string) (string, error) {
	tr, err := postToken(ctx, hc, accountsURL, url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID},
		"client_secret": {clientSecret}, "code": {strings.TrimSpace(code)}})
	if err != nil {
		return "", err
	}
	switch {
	case tr.Error == "invalid_code":
		return "", errors.New("Zoho did not accept the code. Codes work once and for a few minutes only: make a new one in the API Console and paste it at once")
	case tr.Error == "invalid_client" || tr.Error == "invalid_client_secret":
		return "", errors.New("Zoho did not accept the client id or client secret. Check them in the API Console (Self Client › Client Secret), and the data center")
	case tr.Error != "":
		return "", fmt.Errorf("Zoho refused the code: %s", tr.Error)
	case tr.RefreshToken == "":
		return "", errors.New("Zoho gave no refresh token for this code. Make a new code and try again")
	}
	return tr.RefreshToken, nil
}

func (c *zohoClient) accessToken(ctx context.Context, refused string) (string, error) {
	t := c.token
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.access != "" && t.access != refused && time.Now().Before(t.expires) {
		return t.access, nil
	}
	tr, err := postToken(ctx, c.http, c.accountsURL, url.Values{"grant_type": {"refresh_token"}, "client_id": {c.clientID},
		"client_secret": {c.clientSecret}, "refresh_token": {c.refreshToken}})
	if err != nil {
		return "", err
	}
	switch tr.Error {
	case "":
	case "invalid_code", "invalid_client", "invalid_client_secret", "unauthorized_client", "invalid_grant":
		return "", errZohoSignIn
	case "Access Denied", "access_denied":
		return "", errors.New("Zoho limits how often a sign-in may be refreshed; Acorn tries again later")
	default:
		return "", fmt.Errorf("Zoho refused to refresh the sign-in: %s", tr.Error)
	}
	if tr.AccessToken == "" {
		return "", errors.New("Zoho gave no access token")
	}
	life := time.Duration(tr.ExpiresIn) * time.Second
	if life <= 0 {
		life = time.Hour
	}
	t.access, t.expires = tr.AccessToken, time.Now().Add(life-2*time.Minute)
	return t.access, nil
}

func (c *zohoClient) do(ctx context.Context, method, path string, q url.Values, body any, out any) error {
	raw, err := c.raw(ctx, method, path, q, body, "application/json")
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("Zoho Mail answered with something that is not JSON")
	}
	if len(env.Data) == 0 || string(env.Data) == "null" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(env.Data))
	dec.UseNumber()
	return dec.Decode(out)
}

func (c *zohoClient) raw(ctx context.Context, method, path string, q url.Values, body any, accept string) ([]byte, error) {
	tok := ""
	for attempt := 0; ; attempt++ {
		var err error
		if tok, err = c.accessToken(ctx, tok); err != nil {
			return nil, err
		}
		u := strings.TrimRight(c.apiURL, "/") + path
		if len(q) > 0 {
			u += "?" + q.Encode()
		}
		var rd io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				return nil, err
			}
			rd = bytes.NewReader(b)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rd)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Zoho-oauthtoken "+tok)
		req.Header.Set("Accept", accept)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("cannot reach Zoho Mail: %w", stripQuery(err))
		}
		data, rerr := io.ReadAll(io.LimitReader(resp.Body, 60<<20))
		resp.Body.Close()
		if rerr != nil {
			return nil, rerr
		}
		if resp.StatusCode == 401 && attempt == 0 {
			continue
		}
		if resp.StatusCode >= 300 {
			return nil, zohoErr(resp.StatusCode, data)
		}
		// Some errors come with HTTP 200 and an error status in the body.
		if strings.HasPrefix(accept, "application/json") {
			var env struct {
				Status struct {
					Code int `json:"code"`
				} `json:"status"`
			}
			if json.Unmarshal(data, &env) == nil && env.Status.Code >= 300 {
				return nil, zohoErr(env.Status.Code, data)
			}
		}
		return data, nil
	}
}

func zohoErr(status int, data []byte) error {
	var env struct {
		Status struct {
			Description string `json:"description"`
		} `json:"status"`
		Data struct {
			ErrorCode string `json:"errorCode"`
			MoreInfo  string `json:"moreInfo"`
		} `json:"data"`
	}
	_ = json.Unmarshal(data, &env)
	e := &zohoError{HTTP: status, Description: env.Status.Description,
		ErrorCode: env.Data.ErrorCode, MoreInfo: env.Data.MoreInfo}
	if e.Description == "" {
		e.Description = http.StatusText(status)
	}
	if e.ErrorCode == "INVALID_OAUTHSCOPE" {
		e.MoreInfo = "the sign-in lacks a scope; make a new code with " + ZohoScopes
	}
	return e
}

// zid is a Zoho id. The API sends ids as strings or as numbers too large
// for float64; both are kept as text.
type zid string

func (z *zid) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "null" {
		s = ""
	}
	*z = zid(s)
	return nil
}

type zohoAccount struct {
	AccountID           zid    `json:"accountId"`
	PrimaryEmailAddress string `json:"primaryEmailAddress"`
	MailboxAddress      string `json:"mailboxAddress"`
	EmailAddress        []struct {
		MailID      string `json:"mailId"`
		IsPrimary   bool   `json:"isPrimary"`
		IsConfirmed bool   `json:"isConfirmed"`
	} `json:"emailAddress"`
	SendMailDetails []struct {
		FromAddress string `json:"fromAddress"`
		Status      bool   `json:"status"`
	} `json:"sendMailDetails"`
}

func (a zohoAccount) addresses() []string {
	var out []string
	add := func(s string) {
		s = strings.ToLower(strings.TrimSpace(s))
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	add(a.PrimaryEmailAddress)
	add(a.MailboxAddress)
	for _, e := range a.EmailAddress {
		if e.IsConfirmed || e.IsPrimary {
			add(e.MailID)
		}
	}
	for _, d := range a.SendMailDetails {
		if d.Status {
			add(d.FromAddress)
		}
	}
	return out
}

func (c *zohoClient) accounts(ctx context.Context) ([]zohoAccount, error) {
	var out []zohoAccount
	err := c.do(ctx, "GET", "/api/accounts", nil, nil, &out)
	return out, err
}

type zohoFolder struct {
	FolderID   zid    `json:"folderId"`
	FolderName string `json:"folderName"`
	Path       string `json:"path"`
}

func (c *zohoClient) folders(ctx context.Context, acc string) ([]zohoFolder, error) {
	var out []zohoFolder
	err := c.do(ctx, "GET", "/api/accounts/"+acc+"/folders", nil, nil, &out)
	return out, err
}

func (c *zohoClient) createFolder(ctx context.Context, acc, name string) (zohoFolder, error) {
	var f zohoFolder
	err := c.do(ctx, "POST", "/api/accounts/"+acc+"/folders", nil, map[string]any{"folderName": name}, &f)
	return f, err
}

type zohoMessage struct {
	MessageID     zid    `json:"messageId"`
	Subject       string `json:"subject"`
	Sender        string `json:"sender"`
	FromAddress   string `json:"fromAddress"`
	ToAddress     string `json:"toAddress"`
	CcAddress     string `json:"ccAddress"`
	ReceivedTime  zid    `json:"receivedTime"`
	SentDateInGMT zid    `json:"sentDateInGMT"`
	HasAttachment zid    `json:"hasAttachment"`
}

func (c *zohoClient) list(ctx context.Context, acc, folderID string, start, limit int) ([]zohoMessage, error) {
	q := url.Values{"folderId": {folderID}, "start": {fmt.Sprint(start)}, "limit": {fmt.Sprint(limit)},
		"sortBy": {"date"}, "sortorder": {"false"}, "includeto": {"true"}}
	var out []zohoMessage
	err := c.do(ctx, "GET", "/api/accounts/"+acc+"/messages/view", q, nil, &out)
	return out, err
}

func (c *zohoClient) header(ctx context.Context, acc, folderID, msgID string) (string, error) {
	var d struct {
		HeaderContent string `json:"headerContent"`
	}
	err := c.do(ctx, "GET", "/api/accounts/"+acc+"/folders/"+folderID+"/messages/"+msgID+"/header", url.Values{"raw": {"true"}}, nil, &d)
	return d.HeaderContent, err
}

func (c *zohoClient) content(ctx context.Context, acc, folderID, msgID string) (string, error) {
	var d struct {
		Content string `json:"content"`
	}
	err := c.do(ctx, "GET", "/api/accounts/"+acc+"/folders/"+folderID+"/messages/"+msgID+"/content", nil, nil, &d)
	return d.Content, err
}

type zohoAttachment struct {
	AttachmentID   zid    `json:"attachmentId"`
	AttachmentName string `json:"attachmentName"`
	AttachmentSize int64  `json:"attachmentSize"`
}

func (c *zohoClient) attachments(ctx context.Context, acc, folderID, msgID string) ([]zohoAttachment, error) {
	var d struct {
		Attachments []zohoAttachment `json:"attachments"`
	}
	err := c.do(ctx, "GET", "/api/accounts/"+acc+"/folders/"+folderID+"/messages/"+msgID+"/attachmentinfo", nil, nil, &d)
	return d.Attachments, err
}

func (c *zohoClient) attachment(ctx context.Context, acc, folderID, msgID, attID string) ([]byte, error) {
	return c.raw(ctx, "GET", "/api/accounts/"+acc+"/folders/"+folderID+"/messages/"+msgID+"/attachments/"+attID, nil, nil, "application/octet-stream")
}

func (c *zohoClient) move(ctx context.Context, acc, destFolderID, msgID string) error {
	return c.do(ctx, "PUT", "/api/accounts/"+acc+"/updatemessage", nil,
		map[string]any{"mode": "moveMessage", "destfolderId": json.Number(destFolderID), "messageId": []json.Number{json.Number(msgID)}}, nil)
}

type zohoOutgoing struct {
	FromAddress string `json:"fromAddress"`
	ToAddress   string `json:"toAddress"`
	CcAddress   string `json:"ccAddress,omitempty"`
	Subject     string `json:"subject"`
	Content     string `json:"content"`
	MailFormat  string `json:"mailFormat"`
	Action      string `json:"action,omitempty"`
}

func (c *zohoClient) send(ctx context.Context, acc string, m zohoOutgoing) error {
	return c.do(ctx, "POST", "/api/accounts/"+acc+"/messages", nil, m, nil)
}

func (c *zohoClient) reply(ctx context.Context, acc, msgID string, m zohoOutgoing) error {
	m.Action = "reply"
	return c.do(ctx, "POST", "/api/accounts/"+acc+"/messages/"+msgID, nil, m, nil)
}
