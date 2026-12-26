package channels

import (
	"cmp"
	"context"
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/httpx"
)

// A Telegram channel is a bot made with @BotFather. Acorn asks for its messages
// (long polling), so Telegram needs no public address of the server. Private
// chats are linked one by one; the bot is silent to all others.

// tgConfig is the stored setup and state of a Telegram channel.
type tgConfig struct {
	TokenSecret string `json:"tokenSecret"`
	BotUserID   int64  `json:"botUserId,omitempty"`
	BotUsername string `json:"botUsername,omitempty"`
	BotName     string `json:"botName,omitempty"`

	Chats []linkedChat `json:"chats,omitempty"`
	linkCode
	ChatSwitches

	Offset int64 `json:"offset,omitempty"` // next getUpdates offset
}

type linkedChat struct {
	ID       int64     `json:"id"`
	Name     string    `json:"name"`
	LinkedAt time.Time `json:"linkedAt"`
}

// TelegramInfo is the Telegram part of a channel's public view.
type TelegramInfo struct {
	BotUsername string           `json:"botUsername"`
	BotName     string           `json:"botName"`
	TokenSecret string           `json:"tokenSecret"`
	Chats       []LinkedChatInfo `json:"chats"`
	LinkURL     *string          `json:"linkUrl"`
	LinkInfo
	ChatSwitches
}

// TelegramInput sets up a Telegram channel. Give token (pasted) or
// tokenSecret (the name of a vault secret).
type TelegramInput struct {
	Token       *string `json:"token,omitempty"`
	TokenSecret *string `json:"tokenSecret,omitempty"`
	ChatSwitchesInput
}

func (t *tgConfig) clone() *tgConfig {
	if t == nil {
		return nil
	}
	c := *t
	c.Chats = slices.Clone(t.Chats)
	return &c
}

func (t *tgConfig) show(c *Channel) {
	in := &TelegramInfo{BotUsername: t.BotUsername, BotName: t.BotName, TokenSecret: t.TokenSecret, Chats: []LinkedChatInfo{},
		LinkInfo: t.linkCode.info(), ChatSwitches: t.ChatSwitches}
	for _, c := range t.Chats {
		in.Chats = append(in.Chats, LinkedChatInfo{ID: strconv.FormatInt(c.ID, 10), Name: c.Name, LinkedAt: c.LinkedAt})
	}
	if in.LinkCode != nil && t.BotUsername != "" {
		in.LinkURL = domain.Ptr("https://t.me/" + t.BotUsername + "?start=" + *in.LinkCode)
	}
	c.Telegram = in
}

func (t *tgConfig) title() string {
	if t.BotUsername != "" {
		return "@" + t.BotUsername
	}
	return "Telegram"
}

func (t *tgConfig) identify(me tgUser) {
	t.BotUsername, t.BotUserID, t.BotName = me.Username, me.ID, me.FirstName
}

func (t *tgConfig) words() chatWords {
	return chatWords{name: "Telegram", reply: "Reply to this message", stop: "/stop", link: "No chat is linked yet. Open the link in Telegram first."}
}

func (t *tgConfig) chats() []place {
	out := make([]place, 0, len(t.Chats))
	for _, c := range t.Chats {
		out = append(out, tgPlace(c.ID, 0))
	}
	return out
}

func (t *tgConfig) unlink(id string) (bool, error) {
	chat, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return false, httpx.Invalid("Unknown chat.", "")
	}
	n := len(t.Chats)
	t.Chats = slices.DeleteFunc(t.Chats, func(c linkedChat) bool { return c.ID == chat })
	return len(t.Chats) < n, nil
}

func (t *tgConfig) origin(src *domain.MessageSource) place { return place{Chat: src.Ref} }

// noteSecret has nothing to do: a reply in Telegram brings the text of the card
// along, which says that it asked for a secret.
func (t *tgConfig) noteSecret(place) bool { return false }

func (t *tgConfig) client(ctx context.Context, s *Service) (*tgClient, error) {
	token, err := s.secretValue(ctx, t.TokenSecret)
	return s.tgClient(token), err
}

func (t *tgConfig) open(ctx context.Context, s *Service, silent bool) (chatClient, error) {
	c, err := t.client(ctx, s)
	c.silent = silent
	return c, err
}

func (s *Service) tgClient(token string) *tgClient {
	return &tgClient{http: s.http, base: s.TelegramURL, token: token}
}

// working shows "typing…" in the chat, for at most 30 minutes.
func (t *tgConfig) working(s *Service, id string, at place) (done func()) {
	ctx, done := context.WithTimeout(s.ctx, 30*time.Minute)
	c, err := t.client(ctx, s)
	if err != nil {
		s.Log.Warn("channels: no typing in Telegram", "channel", id, "err", err)
		return done
	}
	s.wg.Go(func() {
		// The first one goes out even when the turn ends at once.
		first, stop := context.WithTimeout(s.work, 10*time.Second)
		_ = c.typing(first, at)
		stop()
		for sleep(ctx, 4500*time.Millisecond) {
			_ = c.typing(ctx, at)
		}
	})
	return done
}

func (t *tgConfig) test(ctx context.Context, s *Service, r record) (bool, string) {
	return testChat(ctx, s, r)
}

// check tries a new token with Telegram.
func (t *tgConfig) check(ctx context.Context, s *Service, _ string, all Input) (setup, error) {
	in := all.Telegram
	if in == nil {
		return setup{}, nil
	}
	cred := &credential{current: t.TokenSecret, base: "TELEGRAM_BOT_TOKEN"}
	if err := s.pick(ctx, cred, in.Token, in.TokenSecret); err != nil {
		return setup{}, err
	}
	if cred.name == "" && cred.value == "" {
		return setup{}, httpx.Invalid("Paste the bot token from @BotFather.", "")
	}
	if cred.value == "" {
		return setup{apply: func(r *record) { in.apply(&r.Telegram.ChatSwitches) }}, nil
	}
	me, err := s.tgClient(cred.value).getMe(ctx)
	if err != nil {
		hint := "Copy the token again from @BotFather (/mybots › API Token)."
		if cred.name != "" {
			hint = "Check the value of the secret " + cred.name + "."
		}
		return setup{}, httpx.Invalid(tgHuman(err), hint)
	}
	cred.label = "Telegram bot @" + me.Username
	return setup{creds: []*credential{cred}, apply: func(r *record) {
		t := r.Telegram
		in.apply(&t.ChatSwitches)
		if t.BotUserID != me.ID {
			t.Offset = 0 // each bot counts its updates
		}
		t.TokenSecret = cred.name
		t.identify(me)
	}}, nil
}

// run polls the Bot API for updates until ctx ends.
func (t *tgConfig) run(ctx context.Context, s *Service, id string, _ <-chan struct{}) {
	// The next update to ask for. It goes on also when it cannot be saved:
	// else the same message comes to the bot again and again.
	offset := t.Offset
	fails, identified := 0, false
	// round asks once for updates and handles them. It returns what is wrong,
	// for the user.
	round := func() (problem string) {
		c, err := t.client(ctx, s)
		if err != nil {
			return "No bot token: " + err.Error() + "."
		}
		if !identified {
			me, err := c.getMe(ctx)
			if err != nil {
				return tgHuman(err)
			}
			identified = true
			_, _ = s.update(ctx, id, true, func(r *record) bool {
				changed := r.Telegram.BotUsername != me.Username || r.Telegram.BotUserID != me.ID
				r.Telegram.identify(me)
				return changed
			})
			_ = c.setCommands(ctx)
		}
		if r, ok := s.get(id); ok && len(r.Telegram.Chats) == 0 {
			s.setStatus(id, StateNeedsLink, "Open the link in Telegram to connect your chat.")
		} else {
			s.setStatus(id, StateConnected, "")
		}
		ups, err := c.getUpdates(ctx, offset)
		var te *tgError
		if errors.As(err, &te) && te.Code == 409 && strings.Contains(te.Description, "webhook") {
			err = c.deleteWebhook(ctx)
		}
		if err != nil {
			if errors.As(err, &te) && te.Code == 401 {
				identified = false
			}
			return tgHuman(err)
		}
		for _, u := range ups {
			if ctx.Err() != nil {
				return "" // the next runner takes the rest
			}
			// What has begun is finished, also when the runner is stopped.
			s.handleUpdate(s.work, id, c, u)
			offset = u.UpdateID + 1
			if _, err := s.update(s.work, id, false, func(r *record) bool { r.Telegram.Offset = offset; return true }); err != nil {
				return "Acorn could not save how far it has read: " + err.Error() + "."
			}
		}
		return ""
	}
	for ctx.Err() == nil {
		problem := round()
		if ctx.Err() != nil {
			return
		}
		if problem == "" {
			fails = 0
			continue
		}
		fails++
		s.setStatus(id, StateError, problem)
		if !sleep(ctx, backoff(fails)) {
			return
		}
	}
}

// tgHuman turns a Bot API error into a sentence for the app.
func tgHuman(err error) string {
	var te *tgError
	if errors.As(err, &te) {
		switch {
		case te.Code == 401 || te.Code == 404:
			return "Telegram does not accept the bot token. Check it with @BotFather."
		case te.Code == 409:
			return "Another program reads this Telegram bot's messages. Stop it, or make a new bot for Acorn."
		case te.Code == 429:
			return "Telegram asks Acorn to slow down; it tries again soon."
		}
		return "Telegram: " + te.Description
	}
	return "Cannot reach Telegram: " + err.Error()
}

func (s *Service) handleUpdate(ctx context.Context, id string, c *tgClient, u tgUpdate) {
	defer func() {
		if v := recover(); v != nil {
			s.Log.Error("channels: telegram update panicked", "channel", id, "panic", v)
		}
	}()
	switch {
	case u.Message != nil:
		s.handleTGMessage(ctx, id, c, u.Message)
	case u.CallbackQuery != nil:
		s.handleTGPress(ctx, id, c, u.CallbackQuery)
	}
}

// parseCommand splits "/stop@AcornBot arg" into "stop", "arg". It returns
// "" for text that is not a command for this bot.
func parseCommand(text, botUsername string) (cmd, arg string) {
	if !strings.HasPrefix(text, "/") {
		return "", ""
	}
	first, rest, _ := strings.Cut(text[1:], " ")
	name, at, hasAt := strings.Cut(first, "@")
	if hasAt && !strings.EqualFold(at, botUsername) {
		return "", ""
	}
	return strings.ToLower(name), strings.TrimSpace(rest)
}

// handleTGMessage takes a message. Before a chat is linked, only the code of
// the link counts.
func (s *Service) handleTGMessage(ctx context.Context, id string, c *tgClient, m *tgMessage) {
	r, ok := s.get(id)
	if !ok {
		return
	}
	t, to := r.Telegram, tgPlace(m.Chat.ID, 0)
	text := cmp.Or(m.Text, m.Caption)
	cmd, arg := parseCommand(text, t.BotUsername)
	say := func(msg string) { _ = c.say(ctx, to, msg) }
	if !linkedTo(t, to) {
		switch {
		case cmd == "start" && t.takes(arg):
			s.linkTelegram(ctx, r, m, say)
		case s.refuse(id + ":" + to.Chat):
			say("This bot is private.")
		}
		return
	}
	if cmd == "start" {
		say("This chat is linked to " + s.botName(ctx, r.BotID) + " in Acorn. Send a message to talk to it. /stop stops what it is doing, /tasks shows its background tasks.")
		return
	}
	if s.command(ctx, r, cmd, c, to) {
		return
	}
	files := sync.OnceValues(func() ([]domain.AttachmentRef, []string) { return s.tgAttachments(ctx, c, m) })
	// An answer to a question card ("reply to this message").
	if re := m.ReplyToMessage; re != nil {
		if strings.Contains(re.Text, t.words().noSecrets()) { // the words tell it also when the card has ended
			say(notPassedOn)
			return
		}
		if s.repliedToCard(ctx, id, tgPlace(m.Chat.ID, re.MessageID), text, files, say, t.words()) {
			return
		}
	}
	in := chatMessage{text: text, files: files, source: domain.MessageSource{Kind: r.Kind, ChannelID: id, Ref: to.Chat, From: m.sender()}}
	if len(m.ForwardOrigin) > 0 {
		in.text, in.forwarded = "", text
	}
	s.deliver(ctx, r, in, "Acorn takes text, photos, files and voice notes.", say)
}

// linkTelegram links the chat that sent the code.
func (s *Service) linkTelegram(ctx context.Context, r record, m *tgMessage, say func(string)) {
	if m.Chat.Type != "private" {
		say("Only a private chat can be linked to Acorn.")
		return
	}
	_, err := s.update(ctx, r.ID, true, func(r *record) bool {
		if t := r.Telegram; !linkedTo(t, tgPlace(m.Chat.ID, 0)) {
			t.Chats = append(t.Chats, linkedChat{ID: m.Chat.ID, Name: m.sender(), LinkedAt: domain.Now()})
		}
		r.Telegram.linkCode = linkCode{}
		return true
	})
	if err != nil {
		return
	}
	s.setStatus(r.ID, StateConnected, "")
	say("Linked to Acorn. Messages you send here go to " + s.botName(ctx, r.BotID) + ". /stop stops what it is doing, /tasks shows its background tasks.")
}

// handleTGPress answers a button press on a card.
func (s *Service) handleTGPress(ctx context.Context, id string, c *tgClient, q *tgCallback) {
	r, ok := s.get(id)
	if !ok {
		return
	}
	if q.Message == nil || !linkedTo(r.Telegram, tgPlace(q.Message.Chat.ID, 0)) {
		_ = c.answerCallback(ctx, q.ID, "This bot is private.")
		return
	}
	_ = c.answerCallback(ctx, q.ID, s.pressed(ctx, id, tgPlace(q.Message.Chat.ID, q.Message.MessageID), q.Data, r.Telegram.words()))
}

// tgAttachments downloads the files of a message into uploads.
func (s *Service) tgAttachments(ctx context.Context, c *tgClient, m *tgMessage) ([]domain.AttachmentRef, []string) {
	type want struct {
		id, name, mime string
		size           int64
	}
	stamp := time.Unix(m.Date, 0).UTC().Format("2006-01-02-150405")
	var ws []want
	if n := len(m.Photo); n > 0 {
		p := m.Photo[n-1] // the largest size
		ws = append(ws, want{p.FileID, "photo-" + stamp + ".jpg", "image/jpeg", p.FileSize})
	}
	add := func(f *tgFileRef, fallback string) {
		if f == nil {
			return
		}
		name := f.FileName
		if name == "" {
			name = fallback
		}
		ws = append(ws, want{f.FileID, name, f.MimeType, f.FileSize})
	}
	add(m.Document, "file-"+stamp)
	add(m.Voice, "voice-"+stamp+".ogg")
	add(m.Audio, "audio-"+stamp+".mp3")
	add(m.Video, "video-"+stamp+".mp4")
	add(m.VideoNote, "video-note-"+stamp+".mp4")
	var out []domain.AttachmentRef
	var problems []string
	for _, w := range ws {
		if w.size > maxTelegramFile {
			problems = append(problems, w.name+" is larger than 20 MB (Telegram's limit for bots)")
			continue
		}
		b, fpath, err := c.download(ctx, w.id)
		if err != nil {
			problems = append(problems, w.name+": "+err.Error())
			continue
		}
		name := w.name
		if path.Ext(name) == "" && path.Ext(fpath) != "" {
			name += path.Ext(fpath)
		}
		ref, err := s.saveUpload(ctx, name, w.mime, b)
		if err != nil {
			problems = append(problems, w.name+": "+err.Error())
			continue
		}
		out = append(out, ref)
	}
	return out, problems
}
