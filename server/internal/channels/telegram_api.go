package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// tgClient calls the Telegram Bot API (https://core.telegram.org/bots/api).
type tgClient struct {
	http  *http.Client
	base  string // https://api.telegram.org
	token string
	// silent messages arrive without a sound or a banner.
	silent bool
}

// tgError is an error answer of the Bot API.
type tgError struct {
	Code        int
	Description string
	RetryAfter  int
}

func (e *tgError) Error() string {
	return fmt.Sprintf("Telegram: %s (%d)", e.Description, e.Code)
}

type tgResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

// tgWaits is how long a message waits before it is tried again.
var tgWaits = []time.Duration{time.Second, 4 * time.Second, 15 * time.Second, 40 * time.Second}

// tryAgain says how long to wait before a message is sent once more: Telegram
// asked for a break, was not reachable, or had a fault of its own. It never
// says so when the message may have arrived already.
func tryAgain(err error, wait time.Duration) (time.Duration, bool) {
	var te *tgError
	var dial *net.OpError
	var dns *net.DNSError
	switch {
	case errors.As(err, &te) && te.Code == 429:
		after := time.Duration(te.RetryAfter) * time.Second
		return max(after, wait), after <= 2*time.Minute
	case errors.As(err, &te):
		return wait, te.Code >= 500
	}
	return wait, errors.As(err, &dns) || errors.As(err, &dial) && dial.Op == "dial"
}

// deliver is call for what the user must get: it does not give up at once.
func (c *tgClient) deliver(ctx context.Context, method string, params any, out any) error {
	for i := 0; ; i++ {
		err := c.call(ctx, method, params, out)
		if err == nil || i == len(tgWaits) {
			return err
		}
		wait, again := tryAgain(err, tgWaits[i])
		if !again {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
	}
}

// call posts params as JSON to a method and decodes the result into out.
func (c *tgClient) call(ctx context.Context, method string, params any, out any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.base+"/bot"+c.token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return scrubToken(err, c.token)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	var r tgResponse
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("Telegram answered %s with something that is not JSON", resp.Status)
	}
	if !r.OK {
		return &tgError{Code: r.ErrorCode, Description: r.Description, RetryAfter: r.Parameters.RetryAfter}
	}
	if out != nil {
		return json.Unmarshal(r.Result, out)
	}
	return nil
}

// scrubToken removes the bot token from an error (URLs in net errors).
func scrubToken(err error, token string) error {
	if token == "" || !strings.Contains(err.Error(), token) {
		return err
	}
	return hidden{strings.ReplaceAll(err.Error(), token, "<token>"), err}
}

// hidden is an error with a text that shows no token.
type hidden struct {
	text string
	err  error
}

func (h hidden) Error() string { return h.text }
func (h hidden) Unwrap() error { return h.err }

type tgUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

func (u tgUser) display() string {
	name := strings.TrimSpace(u.FirstName + " " + u.LastName)
	if u.Username != "" {
		if name == "" {
			return "@" + u.Username
		}
		return name + " (@" + u.Username + ")"
	}
	if name == "" {
		return fmt.Sprint(u.ID)
	}
	return name
}

// tgPlace is a chat, or a message in it (0: none).
func tgPlace(chat, message int64) place {
	p := place{Chat: strconv.FormatInt(chat, 10)}
	if message != 0 {
		p.Message = strconv.FormatInt(message, 10)
	}
	return p
}

// tgNumber is the number that Telegram gave to a chat or a message.
func tgNumber(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

type tgChat struct {
	ID        int64  `json:"id"`
	Type      string `json:"type"` // private | group | supergroup | channel
	Title     string `json:"title"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

func (c tgChat) display() string {
	if c.Title != "" {
		return c.Title
	}
	return tgUser{ID: c.ID, FirstName: c.FirstName, LastName: c.LastName, Username: c.Username}.display()
}

type tgPhotoSize struct {
	FileID   string `json:"file_id"`
	FileSize int64  `json:"file_size"`
}

type tgFileRef struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type"`
	FileSize int64  `json:"file_size"`
}

type tgMessage struct {
	MessageID      int64         `json:"message_id"`
	From           *tgUser       `json:"from"`
	Chat           tgChat        `json:"chat"`
	Date           int64         `json:"date"`
	Text           string        `json:"text"`
	Caption        string        `json:"caption"`
	Photo          []tgPhotoSize `json:"photo"`
	Document       *tgFileRef    `json:"document"`
	Voice          *tgFileRef    `json:"voice"`
	Audio          *tgFileRef    `json:"audio"`
	Video          *tgFileRef    `json:"video"`
	VideoNote      *tgFileRef    `json:"video_note"`
	ReplyToMessage *tgMessage    `json:"reply_to_message"`
	// ForwardOrigin is there when somebody else wrote the message first.
	ForwardOrigin json.RawMessage `json:"forward_origin"`
}

// sender names who sent it, or the chat.
func (m *tgMessage) sender() string {
	if m.From != nil {
		return m.From.display()
	}
	return m.Chat.display()
}

type tgCallback struct {
	ID      string     `json:"id"`
	Message *tgMessage `json:"message"`
	Data    string     `json:"data"`
}

type tgUpdate struct {
	UpdateID      int64       `json:"update_id"`
	Message       *tgMessage  `json:"message"`
	CallbackQuery *tgCallback `json:"callback_query"`
}

type tgButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data"`
}

type tgKeyboard struct {
	InlineKeyboard [][]tgButton `json:"inline_keyboard"`
}

func (c *tgClient) getMe(ctx context.Context) (tgUser, error) {
	var u tgUser
	err := c.call(ctx, "getMe", map[string]any{}, &u)
	return u, err
}

// tgPollTimeout is the long-poll time of getUpdates in seconds.
const tgPollTimeout = 50

func (c *tgClient) getUpdates(ctx context.Context, offset int64) ([]tgUpdate, error) {
	var ups []tgUpdate
	err := c.call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": tgPollTimeout,
		"allowed_updates": []string{"message", "callback_query"}}, &ups)
	return ups, err
}

// say sends text as it is.
func (c *tgClient) say(ctx context.Context, to place, text string) error {
	_, err := c.sendMessage(ctx, to, text, false, nil)
	return err
}

// sendMessage sends text (HTML when asHTML is set) and returns where it stands.
func (c *tgClient) sendMessage(ctx context.Context, to place, text string, asHTML bool, kb *tgKeyboard) (place, error) {
	p := map[string]any{"chat_id": tgNumber(to.Chat), "text": text, "link_preview_options": map[string]any{"is_disabled": true}}
	if c.silent {
		p["disable_notification"] = true
	}
	if asHTML {
		p["parse_mode"] = "HTML"
	}
	if kb != nil {
		p["reply_markup"] = kb
	}
	var m tgMessage
	err := c.deliver(ctx, "sendMessage", p, &m)
	return tgPlace(tgNumber(to.Chat), m.MessageID), err
}

// sendMarkdown sends Markdown as Telegram HTML, in parts that are short
// enough. A part Telegram cannot parse goes out as plain text.
func (c *tgClient) sendMarkdown(ctx context.Context, to place, md string) error {
	for _, part := range splitForTelegram(md) {
		_, err := c.sendMessage(ctx, to, part.html, true, nil)
		var te *tgError
		if errors.As(err, &te) && te.Code == 400 {
			_, err = c.sendMessage(ctx, to, part.plain, false, nil)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *tgClient) sendCard(ctx context.Context, to place, card *card) (place, error) {
	return c.sendMessage(ctx, to, card.html(), true, tgButtons(card.buttons))
}

// closeCard changes the text of a sent message and takes its buttons away.
func (c *tgClient) closeCard(ctx context.Context, at place, card *card) error {
	p := map[string]any{"chat_id": tgNumber(at.Chat), "message_id": tgNumber(at.Message), "text": card.html(), "parse_mode": "HTML",
		"link_preview_options": map[string]any{"is_disabled": true}, "reply_markup": tgKeyboard{InlineKeyboard: [][]tgButton{}}}
	err := c.deliver(ctx, "editMessageText", p, nil)
	var e *tgError
	if errors.As(err, &e) && strings.Contains(e.Description, "message is not modified") {
		return nil
	}
	return err
}

func (c *tgClient) typing(ctx context.Context, to place) error {
	return c.call(ctx, "sendChatAction", map[string]any{"chat_id": tgNumber(to.Chat), "action": "typing"}, nil)
}

func (c *tgClient) answerCallback(ctx context.Context, id, text string) error {
	return c.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil)
}

func (c *tgClient) setCommands(ctx context.Context) error {
	return c.call(ctx, "setMyCommands", map[string]any{"commands": []map[string]string{
		{"command": "tasks", "description": "Show what runs in the background"},
		{"command": "stop", "description": "Stop the answer, or the background tasks"},
	}}, nil)
}

func (c *tgClient) deleteWebhook(ctx context.Context) error {
	return c.call(ctx, "deleteWebhook", map[string]any{}, nil)
}

// maxTelegramFile is the largest file the Bot API lets a bot download.
const maxTelegramFile = 20 << 20

// download fetches a file a user sent.
func (c *tgClient) download(ctx context.Context, fileID string) ([]byte, string, error) {
	var f struct {
		FilePath string `json:"file_path"`
	}
	if err := c.call(ctx, "getFile", map[string]any{"file_id": fileID}, &f); err != nil {
		return nil, "", err
	}
	if f.FilePath == "" {
		return nil, "", fmt.Errorf("Telegram did not give the file (it may be larger than 20 MB)")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", c.base+"/file/bot"+c.token+"/"+f.FilePath, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", scrubToken(err, c.token)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, "", fmt.Errorf("Telegram file download: %s", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxTelegramFile+1))
	if err != nil {
		return nil, "", err
	}
	if len(b) > maxTelegramFile {
		return nil, "", fmt.Errorf("the file is larger than 20 MB")
	}
	return b, f.FilePath, nil
}

func (c *tgClient) human(err error) string { return tgHuman(err) }

// tgLooks are the tags of the looks of a card.
var tgLooks = map[look]string{bold: "b", italic: "i", code: "code", block: "pre", quote: "blockquote"}

// html is a card as Telegram takes it.
func (c *card) html() string {
	var b strings.Builder
	for _, s := range c.spans {
		text, tag := html.EscapeString(s.text), tgLooks[s.look]
		if s.look.ownLines() {
			b.WriteString("\n")
		}
		switch s.look {
		case plain:
			b.WriteString(text)
		case longQuote:
			b.WriteString("<blockquote expandable>" + text + "</blockquote>")
		default:
			b.WriteString("<" + tag + ">" + text + "</" + tag + ">")
		}
	}
	return b.String()
}

// tgButtons puts the buttons in rows of two, and the one that says no below.
func tgButtons(bs []button) *tgKeyboard {
	kb := &tgKeyboard{}
	for row := range slices.Chunk(bs[:len(bs)-1], 2) {
		var keys []tgButton
		for _, b := range row {
			keys = append(keys, tgButton{Text: b.text, CallbackData: b.data})
		}
		kb.InlineKeyboard = append(kb.InlineKeyboard, keys)
	}
	no := bs[len(bs)-1]
	kb.InlineKeyboard = append(kb.InlineKeyboard, []tgButton{{Text: no.text, CallbackData: no.data}})
	return kb
}
