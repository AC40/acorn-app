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
	"strings"
	"sync"
	"time"
)

// Zoho data centers: the accounts server (OAuth) and the Mail API host.
// https://www.zoho.com/accounts/protocol/oauth/multi-dc.html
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

// ZohoScopes are the OAuth scopes a Self Client code must have.
const ZohoScopes = "ZohoMail.accounts.READ,ZohoMail.folders.ALL,ZohoMail.messages.ALL"

// errZohoSignIn means the refresh token (or client) is no longer accepted:
// the user must make a new code.
var errZohoSignIn = errors.New("Zoho no longer accepts the stored sign-in")

// zohoError is an error answer of the Zoho Mail API.
type zohoError struct {
	HTTP        int
	Code        int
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

// zohoClient calls the Zoho Mail REST API with OAuth (Self Client).
type zohoClient struct {
	http                   *http.Client
	accountsURL, apiURL    string
	clientID, clientSecret string
	refreshToken           string

	mu      sync.Mutex
	access  string
	expires time.Time
}

// zohoTokens caches access tokens per refresh token, so that runners and
// tools share one (Zoho limits how often tokens may be made).
var zohoTokens = struct {
	sync.Mutex
	m map[string]zohoToken
}{m: map[string]zohoToken{}}

type zohoToken struct {
	access  string
	expires time.Time
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	APIDomain    string `json:"api_domain"`
	Error        string `json:"error"`
}

// postToken calls the accounts server's token endpoint.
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

// stripQuery drops query strings from URL errors (they may hold codes).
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

// exchangeGrantCode trades a Self Client code for a refresh token.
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

// token returns a valid access token, refreshing it when needed.
func (c *zohoClient) token(ctx context.Context, force bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if !force && c.access != "" && now.Before(c.expires) {
		return c.access, nil
	}
	key := c.accountsURL + "|" + c.clientID + "|" + c.refreshToken
	zohoTokens.Lock()
	if t, ok := zohoTokens.m[key]; ok && !force && now.Before(t.expires) {
		zohoTokens.Unlock()
		c.access, c.expires = t.access, t.expires
		return c.access, nil
	}
	zohoTokens.Unlock()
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
	c.access, c.expires = tr.AccessToken, now.Add(life-2*time.Minute)
	zohoTokens.Lock()
	zohoTokens.m[key] = zohoToken{c.access, c.expires}
	zohoTokens.Unlock()
	return c.access, nil
}

// do calls the Mail API. body is JSON-encoded when not nil; out receives
// the "data" field. A 401 refreshes the access token once.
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

// raw calls the Mail API and returns the body of a successful answer.
func (c *zohoClient) raw(ctx context.Context, method, path string, q url.Values, body any, accept string) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		tok, err := c.token(ctx, attempt > 0)
		if err != nil {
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
			Code        int    `json:"code"`
			Description string `json:"description"`
		} `json:"status"`
		Data struct {
			ErrorCode string `json:"errorCode"`
			MoreInfo  string `json:"moreInfo"`
		} `json:"data"`
	}
	_ = json.Unmarshal(data, &env)
	e := &zohoError{HTTP: status, Code: env.Status.Code, Description: env.Status.Description,
		ErrorCode: env.Data.ErrorCode, MoreInfo: env.Data.MoreInfo}
	if e.Description == "" {
		e.Description = http.StatusText(status)
	}
	if status == 401 || e.ErrorCode == "INVALID_OAUTHTOKEN" || e.ErrorCode == "INVALID_OAUTHSCOPE" {
		if e.ErrorCode == "INVALID_OAUTHSCOPE" {
			e.MoreInfo = "the sign-in lacks a scope; make a new code with " + ZohoScopes
		}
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
	IncomingUserName    string `json:"incomingUserName"`
	DisplayName         string `json:"displayName"`
	EmailAddress        []struct {
		MailID      string `json:"mailId"`
		IsAlias     bool   `json:"isAlias"`
		IsPrimary   bool   `json:"isPrimary"`
		IsConfirmed bool   `json:"isConfirmed"`
	} `json:"emailAddress"`
	SendMailDetails []struct {
		FromAddress string `json:"fromAddress"`
		DisplayName string `json:"displayName"`
		Status      bool   `json:"status"`
	} `json:"sendMailDetails"`
}

// addresses returns every address the account may send from.
func (a zohoAccount) addresses() []string {
	var out []string
	add := func(s string) {
		s = strings.ToLower(strings.TrimSpace(s))
		if s != "" && !contains(out, s) {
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
	FolderType string `json:"folderType"`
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

// zohoMessage is one entry of the List Emails API.
type zohoMessage struct {
	MessageID     zid    `json:"messageId"`
	FolderID      zid    `json:"folderId"`
	ThreadID      zid    `json:"threadId"`
	Subject       string `json:"subject"`
	Sender        string `json:"sender"`
	FromAddress   string `json:"fromAddress"`
	ToAddress     string `json:"toAddress"`
	CcAddress     string `json:"ccAddress"`
	ReceivedTime  zid    `json:"receivedTime"`
	SentDateInGMT zid    `json:"sentDateInGMT"`
	HasAttachment zid    `json:"hasAttachment"`
	Summary       string `json:"summary"`
}

// list returns messages of a folder, newest first.
func (c *zohoClient) list(ctx context.Context, acc, folderID string, start, limit int) ([]zohoMessage, error) {
	q := url.Values{"folderId": {folderID}, "start": {fmt.Sprint(start)}, "limit": {fmt.Sprint(limit)},
		"sortBy": {"date"}, "sortorder": {"false"}, "includeto": {"true"}}
	var out []zohoMessage
	err := c.do(ctx, "GET", "/api/accounts/"+acc+"/messages/view", q, nil, &out)
	return out, err
}

// header returns the raw internet headers of a message.
func (c *zohoClient) header(ctx context.Context, acc, folderID, msgID string) (string, error) {
	var d struct {
		HeaderContent string `json:"headerContent"`
	}
	err := c.do(ctx, "GET", "/api/accounts/"+acc+"/folders/"+folderID+"/messages/"+msgID+"/header", url.Values{"raw": {"true"}}, nil, &d)
	return d.HeaderContent, err
}

// content returns the body of a message (HTML).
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

// move moves messages to another folder.
func (c *zohoClient) move(ctx context.Context, acc, destFolderID string, msgIDs ...string) error {
	ids := make([]json.Number, 0, len(msgIDs))
	for _, id := range msgIDs {
		ids = append(ids, json.Number(id))
	}
	return c.do(ctx, "PUT", "/api/accounts/"+acc+"/updatemessage", nil,
		map[string]any{"mode": "moveMessage", "destfolderId": json.Number(destFolderID), "messageId": ids}, nil)
}

// zohoOutgoing is the body of the send and reply APIs.
type zohoOutgoing struct {
	FromAddress string `json:"fromAddress"`
	ToAddress   string `json:"toAddress"`
	CcAddress   string `json:"ccAddress,omitempty"`
	Subject     string `json:"subject"`
	Content     string `json:"content"`
	MailFormat  string `json:"mailFormat"`
	Action      string `json:"action,omitempty"`
}

// send sends a new email.
func (c *zohoClient) send(ctx context.Context, acc string, m zohoOutgoing) error {
	return c.do(ctx, "POST", "/api/accounts/"+acc+"/messages", nil, m, nil)
}

// reply answers a received email; Zoho threads it (In-Reply-To and
// References come from the original).
func (c *zohoClient) reply(ctx context.Context, acc, msgID string, m zohoOutgoing) error {
	m.Action = "reply"
	return c.do(ctx, "POST", "/api/accounts/"+acc+"/messages/"+msgID, nil, m, nil)
}
