package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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

// quiet returns a client whose messages arrive silently when on is set.
func (c *tgClient) quiet(on bool) *tgClient {
	q := *c
	q.silent = on
	return &q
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
	return fmt.Errorf("%s", strings.ReplaceAll(err.Error(), token, "<token>"))
}

type tgUser struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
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
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	FileSize int64  `json:"file_size"`
}

type tgFileRef struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type"`
	FileSize int64  `json:"file_size"`
	Duration int    `json:"duration"`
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

type tgCallback struct {
	ID      string     `json:"id"`
	From    tgUser     `json:"from"`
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
var tgPollTimeout = 50

func (c *tgClient) getUpdates(ctx context.Context, offset int64) ([]tgUpdate, error) {
	var ups []tgUpdate
	err := c.call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": tgPollTimeout,
		"allowed_updates": []string{"message", "callback_query"}}, &ups)
	return ups, err
}

// sendMessage sends text (HTML when html is set) and returns the message id.
func (c *tgClient) sendMessage(ctx context.Context, chatID int64, text string, html bool, kb *tgKeyboard, replyTo int64) (int64, error) {
	p := map[string]any{"chat_id": chatID, "text": text, "link_preview_options": map[string]any{"is_disabled": true}}
	if c.silent {
		p["disable_notification"] = true
	}
	if html {
		p["parse_mode"] = "HTML"
	}
	if kb != nil {
		p["reply_markup"] = kb
	}
	if replyTo != 0 {
		p["reply_parameters"] = map[string]any{"message_id": replyTo, "allow_sending_without_reply": true}
	}
	var m tgMessage
	err := c.call(ctx, "sendMessage", p, &m)
	return m.MessageID, err
}

func (c *tgClient) editMessage(ctx context.Context, chatID, messageID int64, text string, kb *tgKeyboard) error {
	p := map[string]any{"chat_id": chatID, "message_id": messageID, "text": text, "parse_mode": "HTML",
		"link_preview_options": map[string]any{"is_disabled": true}}
	if kb != nil {
		p["reply_markup"] = kb
	}
	err := c.call(ctx, "editMessageText", p, nil)
	if e, ok := err.(*tgError); ok && strings.Contains(e.Description, "message is not modified") {
		return nil
	}
	return err
}

func (c *tgClient) typing(ctx context.Context, chatID int64) error {
	return c.call(ctx, "sendChatAction", map[string]any{"chat_id": chatID, "action": "typing"}, nil)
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
		FileSize int64  `json:"file_size"`
	}
	if err := c.call(ctx, "getFile", map[string]any{"file_id": fileID}, &f); err != nil {
		return nil, "", err
	}
	if f.FilePath == "" {
		return nil, "", fmt.Errorf("Telegram did not give the file (it may be larger than 20 MB)")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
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
