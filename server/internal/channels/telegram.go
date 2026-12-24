package channels

import (
	"context"
	"errors"
	"fmt"
	"html"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/store"
	"acorn/internal/usertz"
)

// tgConfig is the stored setup and state of a Telegram channel.
type tgConfig struct {
	TokenSecret string `json:"tokenSecret"`
	BotUserID   int64  `json:"botUserId,omitempty"`
	BotUsername string `json:"botUsername,omitempty"`
	BotName     string `json:"botName,omitempty"`

	Chats       []linkedChat `json:"chats,omitempty"`
	LinkCode    string       `json:"linkCode,omitempty"`
	LinkExpires time.Time    `json:"linkExpires,omitempty"`

	MirrorAll         bool `json:"mirrorAll"`
	SendApprovals     bool `json:"sendApprovals"`
	SendNotifications bool `json:"sendNotifications"`
	NotifyAllBots     bool `json:"notifyAllBots"`

	Offset int64 `json:"offset,omitempty"` // next getUpdates offset
}

type linkedChat struct {
	ID       int64     `json:"id"`
	Name     string    `json:"name"`
	LinkedAt time.Time `json:"linkedAt"`
}

// TelegramInfo is the Telegram part of a channel's public view.
type TelegramInfo struct {
	BotUsername       string           `json:"botUsername"`
	BotName           string           `json:"botName"`
	TokenSecret       string           `json:"tokenSecret"`
	Chats             []LinkedChatInfo `json:"chats"`
	LinkURL           *string          `json:"linkUrl"`
	LinkCode          *string          `json:"linkCode"`
	LinkExpiresAt     *time.Time       `json:"linkExpiresAt"`
	MirrorAll         bool             `json:"mirrorAll"`
	SendApprovals     bool             `json:"sendApprovals"`
	SendNotifications bool             `json:"sendNotifications"`
	NotifyAllBots     bool             `json:"notifyAllBots"`
}

// LinkedChatInfo is one linked Telegram chat.
type LinkedChatInfo struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	LinkedAt time.Time `json:"linkedAt"`
}

// linkTTL is how long a link code works.
const linkTTL = 30 * time.Minute

func (t *tgConfig) info(now time.Time) *TelegramInfo {
	if t == nil {
		return nil
	}
	in := &TelegramInfo{BotUsername: t.BotUsername, BotName: t.BotName, TokenSecret: t.TokenSecret, Chats: []LinkedChatInfo{},
		MirrorAll: t.MirrorAll, SendApprovals: t.SendApprovals, SendNotifications: t.SendNotifications, NotifyAllBots: t.NotifyAllBots}
	for _, c := range t.Chats {
		in.Chats = append(in.Chats, LinkedChatInfo{ID: strconv.FormatInt(c.ID, 10), Name: c.Name, LinkedAt: c.LinkedAt})
	}
	if t.LinkCode != "" && now.Before(t.LinkExpires) {
		code, exp := t.LinkCode, t.LinkExpires
		in.LinkCode, in.LinkExpiresAt = &code, &exp
		if t.BotUsername != "" {
			u := "https://t.me/" + t.BotUsername + "?start=" + code
			in.LinkURL = &u
		}
	}
	return in
}

func (t *tgConfig) linked(chatID int64) bool {
	for _, c := range t.Chats {
		if c.ID == chatID {
			return true
		}
	}
	return false
}

func (t *tgConfig) chatIDs() []int64 {
	out := make([]int64, 0, len(t.Chats))
	for _, c := range t.Chats {
		out = append(out, c.ID)
	}
	return out
}

// tgState is shared by the Telegram channels: turns that answer to a chat
// and the last refusal per unknown chat.
type tgState struct {
	mu      sync.Mutex
	turns   map[string][]*tgTurn // turn id → channels that follow it
	refused map[string]time.Time
}

// tgTurn is a running turn whose answer goes to a channel's chats.
type tgTurn struct {
	channelID string
	chats     []int64
	origin    bool // the turn's message came from this channel
	stop      context.CancelFunc
}

func newTGState() *tgState {
	return &tgState{turns: map[string][]*tgTurn{}, refused: map[string]time.Time{}}
}

func (s *Service) tgClientFor(ctx context.Context, r record) (*tgClient, error) {
	if r.Telegram == nil {
		return nil, errors.New("not a Telegram channel")
	}
	token, err := s.secretValue(ctx, r.Telegram.TokenSecret)
	if err != nil {
		return nil, err
	}
	return &tgClient{http: s.HTTP, base: s.TelegramURL, token: strings.TrimSpace(token)}, nil
}

// runTelegram polls the Bot API for updates until ctx ends.
func (s *Service) runTelegram(ctx context.Context, id string, kick <-chan struct{}) {
	fails := 0
	identified := false
	fail := func(msg string) bool {
		fails++
		s.setStatus(id, StateError, msg)
		return sleep(ctx, backoff(fails), kick)
	}
	for ctx.Err() == nil {
		r, ok := s.get(id)
		if !ok {
			return
		}
		c, err := s.tgClientFor(ctx, r)
		if err != nil {
			if !fail("No bot token: " + err.Error() + ".") {
				return
			}
			continue
		}
		if !identified {
			me, err := c.getMe(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				if !fail(tgHuman(err)) {
					return
				}
				continue
			}
			identified = true
			_, _ = s.update(ctx, id, true, func(r *record) bool {
				changed := r.Telegram.BotUsername != me.Username || r.Telegram.BotUserID != me.ID
				r.Telegram.BotUsername, r.Telegram.BotUserID, r.Telegram.BotName = me.Username, me.ID, me.FirstName
				return changed
			})
			_ = c.setCommands(ctx)
		}
		if len(r.Telegram.Chats) == 0 {
			s.setStatus(id, StateNeedsLink, "Open the link in Telegram to connect your chat.")
		} else {
			s.setStatus(id, StateConnected, "")
		}
		ups, err := c.getUpdates(ctx, r.Telegram.Offset)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			var te *tgError
			if errors.As(err, &te) && te.Code == 409 && strings.Contains(te.Description, "webhook") {
				_ = c.deleteWebhook(ctx)
				continue
			}
			if errors.As(err, &te) && te.Code == 401 {
				identified = false
			}
			if !fail(tgHuman(err)) {
				return
			}
			continue
		}
		fails = 0
		for _, u := range ups {
			s.handleUpdate(ctx, id, c, u)
			off := u.UpdateID + 1
			_, _ = s.update(ctx, id, false, func(r *record) bool {
				if off <= r.Telegram.Offset {
					return false
				}
				r.Telegram.Offset = off
				return true
			})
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
		s.handleTGCallback(ctx, id, c, u.CallbackQuery)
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

func (s *Service) botName(ctx context.Context, botID string) string {
	if b, err := s.Store.Bot(ctx, botID); err == nil {
		return b.Name
	}
	return "the bot"
}

func (s *Service) handleTGMessage(ctx context.Context, id string, c *tgClient, m *tgMessage) {
	r, ok := s.get(id)
	if !ok {
		return
	}
	t := r.Telegram
	text := m.Text
	if text == "" {
		text = m.Caption
	}
	cmd, arg := parseCommand(text, t.BotUsername)
	chat := m.Chat.ID
	if !t.linked(chat) {
		if cmd == "start" && arg != "" && t.LinkCode != "" && arg == t.LinkCode && s.Now().Before(t.LinkExpires) {
			if m.Chat.Type != "private" {
				_, _ = c.sendMessage(ctx, chat, "Only a private chat can be linked to Acorn.", false, nil, 0)
				return
			}
			name := m.Chat.display()
			if m.From != nil {
				name = m.From.display()
			}
			now := s.Now()
			_, err := s.update(ctx, id, true, func(r *record) bool {
				if !r.Telegram.linked(chat) {
					r.Telegram.Chats = append(r.Telegram.Chats, linkedChat{ID: chat, Name: name, LinkedAt: now})
				}
				r.Telegram.LinkCode, r.Telegram.LinkExpires = "", time.Time{}
				return true
			})
			if err != nil {
				return
			}
			s.setStatus(id, StateConnected, "")
			_, _ = c.sendMessage(ctx, chat, "Linked to Acorn. Messages you send here go to "+s.botName(ctx, r.BotID)+". /stop stops what it is doing, /tasks shows its background tasks.", false, nil, 0)
			return
		}
		key := id + ":" + strconv.FormatInt(chat, 10)
		now := s.Now()
		s.tg.mu.Lock()
		last, seen := s.tg.refused[key]
		send := !seen || now.Sub(last) > 10*time.Minute
		if send {
			s.tg.refused[key] = now
		}
		s.tg.mu.Unlock()
		if !send {
			return
		}
		_, _ = c.sendMessage(ctx, chat, "This bot is private.", false, nil, 0)
		return
	}

	switch cmd {
	case "start":
		_, _ = c.sendMessage(ctx, chat, "This chat is linked to "+s.botName(ctx, r.BotID)+" in Acorn. Send a message to talk to it. /stop stops what it is doing, /tasks shows its background tasks.", false, nil, 0)
		return
	case "stop":
		_, _ = c.sendMessage(ctx, chat, s.stopFromChat(ctx, r.BotID), false, nil, 0)
		return
	case "tasks":
		_ = s.sendTG(ctx, c, chat, taskList(s.openTasks(ctx, r.BotID), s.Now()))
		return
	}

	// An answer to a question card ("reply to this message").
	if m.ReplyToMessage != nil && text != "" {
		if s.answerCard(ctx, id, c, chat, m, text) {
			return
		}
	}

	atts, problems := s.tgAttachments(ctx, c, m)
	if strings.TrimSpace(text) == "" && len(atts) == 0 {
		msg := "Acorn takes text, photos, files and voice notes."
		if len(problems) > 0 {
			msg = "Acorn could not take the file: " + problems[0]
		}
		_, _ = c.sendMessage(ctx, chat, msg, false, nil, 0)
		return
	}
	from := m.Chat.display()
	if m.From != nil {
		from = m.From.display()
	}
	src := &domain.MessageSource{Kind: domain.SourceTelegram, ChannelID: id, Ref: strconv.FormatInt(chat, 10), From: from}
	in := engine.MessageInput{Text: text, Attachments: atts, Source: src}
	if len(m.ForwardOrigin) > 0 && text != "" {
		// The user passed it on; the words are not theirs.
		in.Text, in.Prepared, in.Others = "The user forwards this message of somebody else:\n\n"+text, true, "A forwarded message"
	}
	if _, err := s.Engine.SendUserMessage(ctx, r.BotID, in); err != nil {
		_, _ = c.sendMessage(ctx, chat, "Acorn could not take this message: "+err.Error(), false, nil, 0)
		return
	}
	if len(problems) > 0 {
		_, _ = c.sendMessage(ctx, chat, "Not every file came through: "+strings.Join(problems, "; "), false, nil, 0)
	}
	s.touched(ctx, id)
}

// openTasks are the background tasks of the bot's own chat that have not
// ended, oldest first. Those of a group belong to the group.
func (s *Service) openTasks(ctx context.Context, botID string) []domain.Task {
	ts, err := s.Engine.Tasks(ctx, store.TaskFilter{OwnerID: botID, States: []string{domain.TaskQueued, domain.TaskRunning}, OldestFirst: true})
	if err != nil {
		s.Log.Warn("channels: tasks not read", "err", err)
	}
	return slices.DeleteFunc(ts, func(t domain.Task) bool { return t.GroupID != nil })
}

// stopFromChat stops the answer the bot is working on. When there is none it
// stops the background tasks, so a second /stop ends everything.
func (s *Service) stopFromChat(ctx context.Context, botID string) string {
	stopped := s.Engine.Cancel(ctx, botID)
	open := s.openTasks(ctx, botID)
	switch {
	case stopped && len(open) > 0:
		return "Stopping the answer. " + countTasks(len(open)) + " still running; send /stop again to stop " + map[bool]string{true: "it", false: "them"}[len(open) == 1] + "."
	case stopped:
		return "Stopping."
	case len(open) == 0:
		return "Nothing is running."
	}
	n := 0
	for _, b := range batchesOf(open) {
		k, err := s.Engine.StopTasks(ctx, store.TaskFilter{BatchID: b}, "user")
		if err != nil {
			return "Acorn could not stop the background tasks: " + err.Error()
		}
		n += k
	}
	if n == 1 {
		return "Stopped 1 background task."
	}
	return fmt.Sprintf("Stopped %d background tasks.", n)
}

func batchesOf(ts []domain.Task) []string {
	var out []string
	for _, t := range ts {
		if !slices.Contains(out, t.BatchID) {
			out = append(out, t.BatchID)
		}
	}
	return out
}

func countTasks(n int) string {
	if n == 1 {
		return "1 background task is"
	}
	return fmt.Sprintf("%d background tasks are", n)
}

// taskList is the answer to /tasks, in Markdown.
func taskList(ts []domain.Task, now time.Time) string {
	if len(ts) == 0 {
		return "No background tasks are running."
	}
	var b strings.Builder
	b.WriteString(countTasks(len(ts)) + " running:\n")
	for _, t := range ts {
		b.WriteString("\n• **" + strings.ReplaceAll(domain.Truncate(t.Title, 120), "*", "") + "**")
		switch {
		case t.ApprovalID != nil:
			b.WriteString(" · needs your approval")
		case t.StartedAt == nil:
			b.WriteString(" · waits for its turn")
		default:
			b.WriteString(" · " + runningFor(now.Sub(*t.StartedAt)))
		}
	}
	return b.String() + "\n\n/stop stops them."
}

func runningFor(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just started"
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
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

// --- answers going out ---

// sendTG sends Markdown as Telegram HTML in parts under 4096 characters.
// A part Telegram cannot parse goes out as plain text.
func (s *Service) sendTG(ctx context.Context, c *tgClient, chat int64, md string) error {
	for _, part := range splitForTelegram(md) {
		_, err := c.sendMessage(ctx, chat, part.html, true, nil, 0)
		var te *tgError
		if errors.As(err, &te) && te.Code == 400 {
			_, err = c.sendMessage(ctx, chat, part.plain, false, nil, 0)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// tgChannelsFor returns the enabled Telegram channels of a bot.
func (s *Service) tgChannelsFor(botID string) []record {
	var out []record
	if !s.featureOn() {
		return nil
	}
	for _, r := range s.all() {
		if r.Kind == KindTelegram && r.Enabled && r.Telegram != nil && (botID == "" || r.BotID == botID) {
			out = append(out, r)
		}
	}
	return out
}

// tgTypingLoop shows "typing…" in the chats until ctx ends (at most 30 min).
func (s *Service) tgTypingLoop(ctx context.Context, c *tgClient, chats []int64) {
	// The first one goes out even when the turn ends at once.
	first, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	for _, ch := range chats {
		_ = c.typing(first, ch)
	}
	stop()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(4500 * time.Millisecond):
		}
		for _, ch := range chats {
			_ = c.typing(ctx, ch)
		}
	}
}

// --- approval cards ---

// approvalCard is a sent card, stored as "chanappr:<approvalId>".
type approvalCard struct {
	ChannelID string `json:"channelId"`
	ChatID    int64  `json:"chatId"`
	MessageID int64  `json:"messageId"`
	Text      string `json:"text"` // the card's HTML without the result line
	Question  bool   `json:"question,omitempty"`
	TextReply bool   `json:"textReply,omitempty"`
	Secret    bool   `json:"secret,omitempty"` // asks for a secret: never answered here
}

const cardPrefix = "chanappr:"

// sendApprovalCard posts a card to every linked chat of a channel.
func (s *Service) sendApprovalCard(ctx context.Context, r record, ar domain.ApprovalRequest, task *domain.Task) {
	c, err := s.tgClientFor(ctx, r)
	if err != nil {
		return
	}
	c = c.quiet(s.AppOnline(ctx))
	text, kb, textReply := approvalText(s.botName(ctx, ar.BotID), ar, usertz.Location(ctx, s.Store))
	if task != nil {
		text += "\n<i>Background task: " + html.EscapeString(domain.Truncate(task.Title, 120)) + "</i>"
	}
	var cards []approvalCard
	for _, chat := range r.Telegram.chatIDs() {
		mid, err := c.sendMessage(ctx, chat, text, true, kb, 0)
		if err != nil {
			s.Log.Warn("channels: approval card not sent", "channel", r.ID, "err", err)
			continue
		}
		cards = append(cards, approvalCard{ChannelID: r.ID, ChatID: chat, MessageID: mid, Text: text,
			Question: ar.Kind == approvals.KindQuestion, TextReply: textReply,
			Secret: ar.Kind == approvals.KindSecretRequest})
	}
	if len(cards) == 0 {
		return
	}
	s.cardsMu.Lock()
	defer s.cardsMu.Unlock()
	all := s.loadCards(ctx, ar.ID)
	all = append(all, cards...)
	_ = s.Store.SetSetting(ctx, cardPrefix+ar.ID, string(domain.MustJSON(all)))
	// A decision may have come while the card was being sent.
	if cur, err := s.Store.ApprovalRequest(ctx, ar.ID); err == nil && cur.State != domain.ApprovalPending {
		go s.finishCards(context.WithoutCancel(ctx), cur)
	}
}

func (s *Service) loadCards(ctx context.Context, approvalID string) []approvalCard {
	v, err := s.Store.Setting(ctx, cardPrefix+approvalID)
	if err != nil || v == "" {
		return nil
	}
	var cards []approvalCard
	_ = jsonUnmarshal(v, &cards)
	return cards
}

// finishCards edits the cards of a decided approval to show the result.
func (s *Service) finishCards(ctx context.Context, ar domain.ApprovalRequest) {
	s.cardsMu.Lock()
	cards := s.loadCards(ctx, ar.ID)
	if len(cards) > 0 {
		_ = s.Store.DeleteSetting(ctx, cardPrefix+ar.ID)
	}
	s.cardsMu.Unlock()
	line := resultLine(ar)
	for _, card := range cards {
		r, ok := s.get(card.ChannelID)
		if !ok {
			continue
		}
		c, err := s.tgClientFor(ctx, r)
		if err != nil {
			continue
		}
		if err := c.editMessage(ctx, card.ChatID, card.MessageID, card.Text+"\n\n"+line, &tgKeyboard{InlineKeyboard: [][]tgButton{}}); err != nil {
			s.Log.Warn("channels: approval card not updated", "channel", r.ID, "err", err)
		}
	}
}

// sweepApprovalCards ends the cards of approvals that were decided or
// expired while the server was off.
func (s *Service) sweepApprovalCards(ctx context.Context) {
	all, err := s.Store.SettingsWithPrefix(ctx, cardPrefix)
	if err != nil {
		return
	}
	for k := range all {
		id := strings.TrimPrefix(k, cardPrefix)
		ar, err := s.Store.ApprovalRequest(ctx, id)
		if err != nil {
			_ = s.Store.DeleteSetting(ctx, k)
			continue
		}
		if ar.State != domain.ApprovalPending {
			s.finishCards(ctx, ar)
		}
	}
}

// handleTGCallback answers a button press on a card.
func (s *Service) handleTGCallback(ctx context.Context, id string, c *tgClient, q *tgCallback) {
	r, ok := s.get(id)
	if !ok {
		return
	}
	if q.Message == nil || !r.Telegram.linked(q.Message.Chat.ID) {
		_ = c.answerCallback(ctx, q.ID, "This bot is private.")
		return
	}
	parts := strings.Split(q.Data, ":")
	if len(parts) != 3 || parts[0] != "ap" {
		_ = c.answerCallback(ctx, q.ID, "")
		return
	}
	apID, act := parts[1], parts[2]
	// Only cards this channel sent to this chat can be answered from it.
	known := false
	for _, card := range s.loadCards(ctx, apID) {
		if card.ChannelID == id && card.ChatID == q.Message.Chat.ID && card.MessageID == q.Message.MessageID {
			known = true
		}
	}
	ar, err := s.Store.ApprovalRequest(ctx, apID)
	if err != nil || !known {
		_ = c.answerCallback(ctx, q.ID, "This request is no longer open.")
		if err == nil {
			s.finishCards(ctx, ar)
		}
		return
	}
	var decision string
	switch {
	case act == "o":
		decision = domain.DecisionAllowOnce
	case act == "a":
		decision = domain.DecisionAllowAlways
	case act == "d", act == "x":
		decision = domain.DecisionDeny
	case strings.HasPrefix(act, "q"):
		i, err := strconv.Atoi(act[1:])
		if err != nil || i < 0 || i >= len(ar.Options) {
			_ = c.answerCallback(ctx, q.ID, "")
			return
		}
		decision = ar.Options[i].ID
	default:
		_ = c.answerCallback(ctx, q.ID, "")
		return
	}
	if _, err := s.Approvals.Decide(ctx, apID, decision, "", "Telegram"); err != nil {
		msg := "Could not answer: " + err.Error()
		if errors.Is(err, approvals.ErrNotPending) {
			msg = "This request was already answered."
			if cur, err := s.Store.ApprovalRequest(ctx, apID); err == nil {
				go s.finishCards(context.WithoutCancel(ctx), cur)
			}
		}
		_ = c.answerCallback(ctx, q.ID, msg)
		return
	}
	_ = c.answerCallback(ctx, q.ID, "Done")
	// The card is edited when approval.resolved arrives.
}
