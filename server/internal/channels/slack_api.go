package channels

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"acorn/internal/domain"
)

// slackClient calls the Slack Web API (https://docs.slack.dev/apis/web-api)
// and opens Socket Mode connections. The bot token (xoxb-) does the work;
// the app token (xapp-) only opens connections.
type slackClient struct {
	http     *http.Client
	base     string // https://slack.com/api
	botToken string
	appToken string
	log      *slog.Logger
}

// slackError is an error answer of the Web API.
type slackError struct {
	Method string
	Code   string // "invalid_auth"
	Needed string // the scope that is missing
}

func (e *slackError) Error() string {
	if e.Code == "missing_scope" && e.Needed != "" {
		return "Slack: the app misses the permission " + e.Needed
	}
	return "Slack: " + e.Code + " (" + e.Method + ")"
}

func isSlackError(err error, codes ...string) bool {
	var se *slackError
	return errors.As(err, &se) && slices.Contains(codes, se.Code)
}

// slackLimit is the longest wait after "too many requests" that a call takes.
const slackLimit = 60 * time.Second

// call posts params as a form, which every method takes, and decodes the
// answer into out. Values that are not strings go as JSON. When Slack asks
// Acorn to slow down, it waits and tries again.
func (c *slackClient) call(ctx context.Context, token, method string, params map[string]any, out any) error {
	form := url.Values{}
	for k, v := range params {
		if s, ok := v.(string); ok {
			form.Set(k, s)
			continue
		}
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		form.Set(k, string(b))
	}
	for try := 0; ; try++ {
		wait, err := c.post(ctx, token, method, form, out)
		if wait == 0 || try == 3 || wait > slackLimit {
			return err
		}
		if !sleep(ctx, wait) {
			return ctx.Err()
		}
	}
}

// post makes one request. wait is set when Slack wants a pause first.
func (c *slackClient) post(ctx context.Context, token, method string, form url.Values, out any) (wait time.Duration, err error) {
	req, err := http.NewRequestWithContext(ctx, "POST", c.base+"/"+method, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		n, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return time.Duration(max(n, 1)) * time.Second, &slackError{Method: method, Code: "ratelimited"}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return 0, err
	}
	var r struct {
		OK     bool   `json:"ok"`
		Error  string `json:"error"`
		Needed string `json:"needed"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return 0, fmt.Errorf("Slack answered %s with something that is not JSON", resp.Status)
	}
	if !r.OK {
		return 0, &slackError{Method: method, Code: cmp.Or(r.Error, resp.Status), Needed: r.Needed}
	}
	if out != nil {
		return 0, json.Unmarshal(raw, out)
	}
	return 0, nil
}

// ofSlack reports whether an address that came from Slack leads to Slack.
// Tokens and files go nowhere else.
func (c *slackClient) ofSlack(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if base, err := url.Parse(c.base); err == nil && base.Scheme == "http" {
		return u.Host == base.Host // the server of the tests
	}
	host := strings.ToLower(u.Hostname())
	return (u.Scheme == "https" || u.Scheme == "wss") && (host == "slack.com" || strings.HasSuffix(host, ".slack.com"))
}

type slackAuth struct {
	Team   string `json:"team"`
	TeamID string `json:"team_id"`
	User   string `json:"user"`
	UserID string `json:"user_id"`
}

func (c *slackClient) authTest(ctx context.Context) (slackAuth, error) {
	var a slackAuth
	err := c.call(ctx, c.botToken, "auth.test", nil, &a)
	return a, err
}

// openSocket asks for the address of a new Socket Mode connection. It works
// once and holds a ticket, so it stays out of logs.
func (c *slackClient) openSocket(ctx context.Context) (string, error) {
	var r struct {
		URL string `json:"url"`
	}
	if err := c.call(ctx, c.appToken, "apps.connections.open", nil, &r); err != nil {
		return "", err
	}
	if !c.ofSlack(r.URL) {
		return "", errors.New("Slack gave an address that is not its own")
	}
	return r.URL, nil
}

func (c *slackClient) dial(ctx context.Context, address string) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, address, &websocket.DialOptions{HTTPClient: c.http})
	if err != nil {
		return nil, withoutAddress(err)
	}
	conn.SetReadLimit(8 << 20)
	return conn, nil
}

// withoutAddress takes the address out of the error of a request. It can hold a
// ticket, and errors are shown in the apps.
func withoutAddress(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// slackTo are the parameters that name a chat, and the thread the user wrote in.
func slackTo(to place) map[string]any {
	m := map[string]any{"channel": to.Chat}
	if to.Thread != "" {
		m["thread_ts"] = to.Thread
	}
	return m
}

// slackEscape makes text literal: these three signs start markup in Slack.
var slackEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func (c *slackClient) say(ctx context.Context, to place, text string) error {
	_, err := c.send(ctx, to, text, nil)
	return err
}

// slackMarkdown leaves room below the 12,000 characters Slack takes in the
// Markdown of one message; slackPlain is the length it suggests for text.
const (
	slackMarkdown = 11000
	slackPlain    = 3500
)

// sendMarkdown sends Markdown, which Slack formats itself. A part it cannot
// show goes out as plain text.
func (c *slackClient) sendMarkdown(ctx context.Context, to place, md string) error {
	for _, part := range splitMarkdown(md, slackMarkdown) {
		_, err := c.send(ctx, to, domain.Truncate(part, slackPlain), []any{map[string]any{"type": "markdown", "text": part}})
		if isSlackError(err, "invalid_blocks", "invalid_blocks_format", "msg_blocks_too_long", "msg_too_long") {
			for _, p := range splitMarkdown(part, slackPlain) {
				if err = c.say(ctx, to, p); err != nil {
					break
				}
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *slackClient) human(err error) string { return slackHuman(err, "bot token") }

// send posts a message and returns where it stands. text is
// literal; with blocks it is what notifications and screen readers get. Links
// get no preview: Slack would open them.
func (c *slackClient) send(ctx context.Context, to place, text string, blocks []any) (place, error) {
	p := slackTo(to)
	p["text"], p["mrkdwn"], p["unfurl_links"], p["unfurl_media"] = slackEscape.Replace(text), false, false, false
	if len(blocks) > 0 {
		p["blocks"] = blocks
	}
	var r struct {
		TS string `json:"ts"`
	}
	err := c.call(ctx, c.botToken, "chat.postMessage", p, &r)
	return place{Chat: to.Chat, Message: r.TS}, err
}

func (c *slackClient) sendCard(ctx context.Context, to place, card *card) (place, error) {
	return c.send(ctx, to, card.text(), append(richBlocks(card), slackButtons(card.buttons)...))
}

// closeCard puts card in place of a card, without buttons.
func (c *slackClient) closeCard(ctx context.Context, at place, card *card) error {
	return c.call(ctx, c.botToken, "chat.update",
		map[string]any{"channel": at.Chat, "ts": at.Message, "text": slackEscape.Replace(card.text()), "blocks": richBlocks(card)}, nil)
}

// seen puts the eyes on a message while the bot works on it, or takes them
// away.
func (c *slackClient) seen(ctx context.Context, at place, on bool) error {
	method := "reactions.remove"
	if on {
		method = "reactions.add"
	}
	return c.call(ctx, c.botToken, method, map[string]any{"channel": at.Chat, "timestamp": at.Message, "name": "eyes"}, nil)
}

// history returns the messages of a direct message after oldest. Slack leaves
// out what was written in threads.
func (c *slackClient) history(ctx context.Context, channel, oldest string) ([]slackMessage, error) {
	return c.messages(ctx, "conversations.history", map[string]any{"channel": channel, "oldest": oldest})
}

// replies returns the messages of a thread after oldest. Slack may add the one
// that the thread begins with.
func (c *slackClient) replies(ctx context.Context, channel, thread, oldest string) ([]slackMessage, error) {
	return c.messages(ctx, "conversations.replies", map[string]any{"channel": channel, "ts": thread, "oldest": oldest})
}

// messages reads all pages of a list of messages.
func (c *slackClient) messages(ctx context.Context, method string, params map[string]any) (out []slackMessage, err error) {
	params["limit"] = "200"
	for {
		var r struct {
			Messages []slackMessage `json:"messages"`
			Meta     struct {
				NextCursor string `json:"next_cursor"`
			} `json:"response_metadata"`
		}
		if err := c.call(ctx, c.botToken, method, params, &r); err != nil {
			return nil, err
		}
		out = append(out, r.Messages...)
		if r.Meta.NextCursor == "" {
			return out, nil
		}
		params["cursor"] = r.Meta.NextCursor
	}
}

// slackFileTime is how long one file may take.
const slackFileTime = 10 * time.Minute

// fileHTTP is a client for files: more time, and no way to another address.
func (c *slackClient) fileHTTP() *http.Client {
	h := *c.http
	h.Timeout = slackFileTime
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &h
}

// maxSlackFile is the largest file taken from a message, as in Telegram.
const maxSlackFile = 20 << 20

func (c *slackClient) download(ctx context.Context, address string) ([]byte, error) {
	if !c.ofSlack(address) {
		return nil, errors.New("the file is not stored in Slack")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.botToken)
	resp, err := c.fileHTTP().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// Without the permission Slack sends the reader to its sign-in page.
		return nil, errors.New("Slack did not hand it over; the app needs the permission files:read")
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxSlackFile+1))
	if err == nil && len(b) > maxSlackFile {
		return nil, errors.New("it is larger than 20 MB")
	}
	return b, err
}

// upload puts a file into Slack and returns its id. Nobody sees it before it is
// shared.
func (c *slackClient) upload(ctx context.Context, name, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if fi.Size() == 0 {
		return "", errors.New("the file is empty")
	}
	var r struct {
		UploadURL string `json:"upload_url"`
		FileID    string `json:"file_id"`
	}
	if err := c.call(ctx, c.botToken, "files.getUploadURLExternal", map[string]any{"filename": name, "length": strconv.FormatInt(fi.Size(), 10)}, &r); err != nil {
		return "", err
	}
	if !c.ofSlack(r.UploadURL) {
		return "", errors.New("Slack gave an address that is not its own")
	}
	req, err := http.NewRequestWithContext(ctx, "POST", r.UploadURL, f)
	if err != nil {
		return "", err
	}
	req.ContentLength = fi.Size()
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := c.fileHTTP().Do(req)
	if err != nil {
		return "", withoutAddress(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Slack answered %s", resp.Status)
	}
	return r.FileID, nil
}

type slackShared struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// sendFiles shows files in a direct message.
func (c *slackClient) sendFiles(ctx context.Context, to place, files []domain.Upload, comment string) (failed []string) {
	var sent []slackShared
	var names []string
	for _, f := range files {
		id, err := c.upload(ctx, f.Name, f.Path)
		if err != nil {
			c.log.Warn("channels: file not sent to Slack", "err", err)
			failed = append(failed, f.Name)
			continue
		}
		sent, names = append(sent, slackShared{ID: id, Title: f.Name}), append(names, f.Name)
	}
	if len(sent) == 0 {
		return failed
	}
	p := slackTo(to)
	delete(p, "channel")
	p["channel_id"], p["files"] = to.Chat, sent
	if comment != "" {
		p["initial_comment"] = slackEscape.Replace(comment)
	}
	if err := c.call(ctx, c.botToken, "files.completeUploadExternal", p, nil); err != nil {
		c.log.Warn("channels: files not sent to Slack", "err", err)
		failed = append(failed, names...)
	}
	return failed
}

// --- what comes in ---

// slackEnvelope is one frame of a Socket Mode connection.
type slackEnvelope struct {
	Type       string          `json:"type"` // hello | events_api | interactive | disconnect
	EnvelopeID string          `json:"envelope_id"`
	Payload    json.RawMessage `json:"payload"`
	Reason     string          `json:"reason"`
	// Connections are those that the app has now, this one included.
	Connections int `json:"num_connections"`
	Info        struct {
		AppID string `json:"app_id"`
	} `json:"connection_info"`
}

// slackMessage is a message event, or a message of the history.
type slackMessage struct {
	Type        string      `json:"type"`
	Subtype     string      `json:"subtype"`
	ChannelType string      `json:"channel_type"`
	Channel     string      `json:"channel"`
	User        string      `json:"user"`
	BotID       string      `json:"bot_id"`
	Text        string      `json:"text"`
	TS          string      `json:"ts"`
	ThreadTS    string      `json:"thread_ts"`
	LatestReply string      `json:"latest_reply"` // of the thread that begins here
	Files       []slackFile `json:"files"`
	// Attachments are messages of others that the user shares, and previews.
	Attachments []struct {
		IsShare    bool   `json:"is_share"`
		AuthorName string `json:"author_name"`
		Text       string `json:"text"`
		Fallback   string `json:"fallback"`
	} `json:"attachments"`
}

// place is where the message stands.
func (m slackMessage) place() place {
	return place{Chat: m.Channel, Thread: m.ThreadTS, Message: m.TS}
}

type slackFile struct {
	Name       string `json:"name"`
	Title      string `json:"title"`
	MimeType   string `json:"mimetype"`
	Size       int64  `json:"size"`
	IsExternal bool   `json:"is_external"`
	URL        string `json:"url_private"`
	Download   string `json:"url_private_download"`
}

// slackPress is a press on a button (a block_actions payload).
type slackPress struct {
	Type string `json:"type"`
	User struct {
		ID string `json:"id"`
	} `json:"user"`
	Channel struct {
		ID string `json:"id"`
	} `json:"channel"`
	Message struct {
		TS string `json:"ts"`
	} `json:"message"`
	Actions []struct {
		Value string `json:"value"`
	} `json:"actions"`
}
