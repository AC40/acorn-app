package channels

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/store"
)

// messenger is a channel to a chat program: Telegram or Slack. It says what
// differs between them. Who gets an answer, a card or a notification is decided
// in this file, for all of them.
type messenger interface {
	part
	words() chatWords
	switches() *ChatSwitches
	link() *linkCode
	// chats are the linked chats.
	chats() []place
	// unlink forgets a linked chat, and reports whether there was one.
	unlink(id string) (bool, error)
	// origin is the message that a turn answers.
	origin(src *domain.MessageSource) place
	// noteSecret remembers a card that asks for a secret longer than the card
	// is open. It reports whether the messenger needs that.
	noteSecret(card place) bool
	// working shows in the chat that the bot works on a message, until done.
	working(s *Service, id string, at place) (done func())
	// open returns the client. silent messages arrive without a sound.
	open(ctx context.Context, s *Service, silent bool) (chatClient, error)
}

// chatClient writes to a chat program.
type chatClient interface {
	// say sends text as it is.
	say(ctx context.Context, to place, text string) error
	sendMarkdown(ctx context.Context, to place, md string) error
	// sendCard returns where the card stands.
	sendCard(ctx context.Context, to place, c *card) (place, error)
	// closeCard puts c in place of a card.
	closeCard(ctx context.Context, at place, c *card) error
	// human turns an error into a sentence for the apps.
	human(err error) string
}

// fileClient is a chatClient that also takes files.
type fileClient interface {
	// sendFiles returns the names of those that did not get there.
	sendFiles(ctx context.Context, to place, files []domain.Upload, comment string) (failed []string)
}

// chatWords are what a messenger calls things.
type chatWords struct {
	name  string
	reply string // how a card is answered with text
	stop  string // the command that stops the bot
	link  string // what to do when no chat is linked
}

func (w chatWords) noSecrets() string {
	return "Do not send it here: " + w.name + " keeps your messages."
}

// place is a chat, or a thread or a message in it.
type place struct{ Chat, Thread, Message string }

// linkedTo reports whether a chat is still linked.
func linkedTo(m messenger, at place) bool {
	return slices.ContainsFunc(m.chats(), func(p place) bool { return p.Chat == at.Chat })
}

// ChatSwitches are what the user chose for a chat.
type ChatSwitches struct {
	MirrorAll         bool `json:"mirrorAll"`
	SendApprovals     bool `json:"sendApprovals"`
	SendNotifications bool `json:"sendNotifications"`
	NotifyAllBots     bool `json:"notifyAllBots"`
}

func (c *ChatSwitches) switches() *ChatSwitches { return c }

// ChatSwitchesInput changes the switches that it names.
type ChatSwitchesInput struct {
	MirrorAll         *bool `json:"mirrorAll,omitempty"`
	SendApprovals     *bool `json:"sendApprovals,omitempty"`
	SendNotifications *bool `json:"sendNotifications,omitempty"`
	NotifyAllBots     *bool `json:"notifyAllBots,omitempty"`
}

func (in ChatSwitchesInput) apply(c *ChatSwitches) {
	set(&c.MirrorAll, in.MirrorAll)
	set(&c.SendApprovals, in.SendApprovals)
	set(&c.SendNotifications, in.SendNotifications)
	set(&c.NotifyAllBots, in.NotifyAllBots)
}

// set writes a value that was given.
func set[T any](dst, v *T) {
	if v != nil {
		*dst = *v
	}
}

// linkCode links a chat to a channel. It works once.
type linkCode struct {
	LinkCode    string    `json:"linkCode,omitempty"`
	LinkExpires time.Time `json:"linkExpires,omitempty"`
}

// linkTTL is how long a link code works.
const linkTTL = 30 * time.Minute

func newLinkCode() linkCode { return linkCode{randomCode(12), domain.Now().Add(linkTTL)} }

func (l *linkCode) link() *linkCode { return l }

func (l linkCode) takes(code string) bool {
	return l.LinkCode != "" && l.LinkCode == code && domain.Now().Before(l.LinkExpires)
}

// LinkInfo is the link code in the public view of a channel.
type LinkInfo struct {
	LinkCode      *string    `json:"linkCode"`
	LinkExpiresAt *time.Time `json:"linkExpiresAt"`
}

func (l linkCode) info() LinkInfo {
	if !l.takes(l.LinkCode) {
		return LinkInfo{}
	}
	return LinkInfo{LinkCode: &l.LinkCode, LinkExpiresAt: &l.LinkExpires}
}

// randomCode returns n lowercase letters and digits.
func randomCode(n int) string {
	const alphabet = "abcdefghijkmnpqrstuvwxyz23456789"
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

// LinkedChatInfo is a linked chat.
type LinkedChatInfo struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	LinkedAt time.Time `json:"linkedAt"`
}

// chat is the messenger of a channel (nil: it is no chat).
func (r *record) chat() messenger {
	m, _ := r.part().(messenger)
	return m
}

// chatsOf returns the enabled channels to linked chats that a bot has ("": of
// all bots).
func (s *Service) chatsOf(botID string) []record {
	if !s.featureOn() {
		return nil
	}
	return slices.DeleteFunc(s.all(), func(r record) bool {
		return !r.Enabled || botID != "" && r.BotID != botID || r.chat() == nil || len(r.chat().chats()) == 0
	})
}

// toChat queues a job for a channel, behind what goes there already.
func (s *Service) toChat(channelID string, silent bool, job func(ctx context.Context, m messenger, c chatClient)) {
	s.inOrder(channelID, func(ctx context.Context) {
		r, ok := s.get(channelID)
		if !ok || !r.Enabled {
			return
		}
		c, err := r.chat().open(ctx, s, silent)
		if err != nil {
			s.Log.Warn("channels: nothing sent", "channel", channelID, "err", err)
			return
		}
		job(ctx, r.chat(), c)
	})
}

// testChat sends a test message to every linked chat.
func testChat(ctx context.Context, s *Service, r record) (ok bool, message string) {
	m := r.chat()
	if len(m.chats()) == 0 {
		return false, m.words().link
	}
	c, err := m.open(ctx, s, false)
	if err != nil {
		return false, err.Error()
	}
	ok, message = true, "Sent a test message to "+m.words().name+"."
	for _, to := range m.chats() {
		if err := c.say(ctx, to, "Test from Acorn: this chat reaches "+s.botName(ctx, r.BotID)+"."); err != nil {
			ok, message = false, c.human(err)
		}
	}
	return ok, message
}

// --- what comes in ---

// refuse reports whether a stranger gets an answer: one in ten minutes. who
// names the channel and them.
func (s *Service) refuse(who string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.refused[who]) < 10*time.Minute {
		return false
	}
	s.refused[who] = time.Now()
	return true
}

// chatMessage is a message of the user from a messenger.
type chatMessage struct {
	text      string
	forwarded string // what somebody else wrote, and the user passes on
	files     func() ([]domain.AttachmentRef, []string)
	source    domain.MessageSource
}

// deliver gives a message to the bot of a channel. takes says what the
// messenger can bring.
func (s *Service) deliver(ctx context.Context, r record, m chatMessage, takes string, say func(string)) {
	atts, problems := m.files()
	in := engine.MessageInput{Text: m.text, Attachments: atts, Source: &m.source}
	if m.forwarded != "" {
		// The user passed it on; the words are not theirs.
		in.Text = strings.TrimSpace(m.text + "\n\nThe user forwards this message of somebody else:\n\n" + m.forwarded)
		in.Prepared, in.Others = true, "A forwarded message"
	}
	if strings.TrimSpace(in.Text) == "" && len(atts) == 0 {
		if len(problems) > 0 {
			takes = "Acorn could not take the file: " + problems[0]
		}
		say(takes)
		return
	}
	if _, err := s.Engine.SendUserMessage(ctx, r.BotID, in); err != nil {
		say("Acorn could not take this message: " + err.Error())
		return
	}
	if len(problems) > 0 {
		say("Not every file came through: " + strings.Join(problems, "; "))
	}
	s.touched(ctx, r.ID)
}

// command does what a command of the chat says. It reports whether cmd is one.
func (s *Service) command(ctx context.Context, r record, cmd string, c chatClient, to place) bool {
	w := r.chat().words()
	switch cmd {
	case "stop":
		_ = c.say(ctx, to, s.stopFromChat(ctx, r.BotID, w.stop))
	case "tasks":
		_ = c.sendMarkdown(ctx, to, taskList(s.openTasks(ctx, r.BotID), domain.Now(), w.stop))
	default:
		return false
	}
	return true
}

func (s *Service) botName(ctx context.Context, botID string) string {
	if b, err := s.Store.Bot(ctx, botID); err == nil {
		return b.Name
	}
	return "the bot"
}

// openTasks are the background tasks of the bot's own chat that have not
// ended, oldest first. Those of a group belong to the group.
func (s *Service) openTasks(ctx context.Context, botID string) []domain.Task {
	ts, err := s.Engine.Tasks(ctx, store.TaskFilter{OwnerID: botID, States: []domain.TaskState{domain.TaskQueued, domain.TaskRunning}, OldestFirst: true})
	if err != nil {
		s.Log.Warn("channels: tasks not read", "err", err)
	}
	return slices.DeleteFunc(ts, func(t domain.Task) bool { return t.GroupID != nil })
}

// stopFromChat stops the answer the bot is working on. When there is none it
// stops the background tasks, so a second stop ends everything. word is the
// command of the chat: "/stop" in Telegram.
func (s *Service) stopFromChat(ctx context.Context, botID, word string) string {
	stopped := s.Engine.Cancel(ctx, botID)
	open := s.openTasks(ctx, botID)
	switch {
	case stopped && len(open) > 0:
		return "Stopping the answer. " + countTasks(len(open)) + " still running; send " + word + " again to stop " + map[bool]string{true: "it", false: "them"}[len(open) == 1] + "."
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

// taskList is the answer to /tasks, in Markdown. stop is the command that
// stops them.
func taskList(ts []domain.Task, now time.Time, stop string) string {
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
	return b.String() + "\n\n" + stop + " stops them."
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

// --- what goes out ---

// chatTurn is a running turn whose answer goes to a messenger.
type chatTurn struct {
	channelID string
	to        []place
	origin    bool   // the turn answers a message from there
	done      func() // the bot works no more on that message
}

func (s *Service) turnStarted(t turnEvent) {
	chans := s.chatsOf(t.BotID)
	if len(chans) == 0 {
		return
	}
	src, toUser, ok := s.audience(t)
	if !ok {
		return
	}
	for _, r := range chans {
		m := r.chat()
		turn := chatTurn{channelID: r.ID, to: m.chats(), done: func() {}}
		if r.cameFrom(src) {
			at := m.origin(src)
			if !linkedTo(m, at) {
				continue // another chat is linked by now
			}
			turn.to, turn.origin, turn.done = []place{at}, true, m.working(s, r.ID, at)
		} else if !toUser || !m.switches().MirrorAll {
			continue
		}
		s.mu.Lock()
		s.turns[t.TurnID] = append(s.turns[t.TurnID], turn)
		s.mu.Unlock()
	}
}

func (s *Service) turnCompleted(t turnEvent) {
	s.mu.Lock()
	turns := s.turns[t.TurnID]
	delete(s.turns, t.TurnID)
	s.mu.Unlock()
	if len(turns) == 0 {
		return
	}
	online := s.AppOnline(s.work)
	for _, turn := range turns {
		if turn.origin || !online { // the app shows the rest
			s.sendAnswer(t, turn, online)
		}
		turn.done()
	}
}

// sendAnswer queues the answer of a turn, and the files the bot put into its
// chat.
func (s *Service) sendAnswer(t turnEvent, turn chatTurn, silent bool) {
	text := s.answerFor(t, turn.origin)
	s.toChat(turn.channelID, silent, func(ctx context.Context, m messenger, c chatClient) {
		for _, to := range turn.to {
			if !linkedTo(m, to) {
				continue
			}
			if text != "" {
				if err := c.sendMarkdown(ctx, to, text); err != nil {
					s.Log.Warn("channels: answer not sent", "channel", turn.channelID, "err", err)
				}
			}
			if f, ok := c.(fileClient); ok {
				s.sendFiles(ctx, t, to, f, func(msg string) { _ = c.say(ctx, to, msg) }, m.words().name)
			}
		}
		if turn.origin {
			s.touched(ctx, turn.channelID)
		}
	})
}

// sendFiles sends the files the bot put into its chat in a turn.
func (s *Service) sendFiles(ctx context.Context, t turnEvent, to place, c fileClient, say func(string), name string) {
	items, err := s.Store.TurnItems(ctx, t.ThreadID, t.TurnID)
	if err != nil {
		s.Log.Warn("channels: files of a turn not read", "turn", t.TurnID, "err", err)
		return
	}
	for _, it := range items {
		var d domain.FilesData
		if it.Kind != domain.KindFiles || json.Unmarshal(it.Data, &d) != nil {
			continue
		}
		var files []domain.Upload
		var failed []string
		for _, f := range d.Files {
			up, err := s.Store.Upload(ctx, f.ID)
			if err != nil {
				s.Log.Warn("channels: file not sent", "err", err)
				failed = append(failed, f.Name)
				continue
			}
			up.Name = f.Name
			files = append(files, up)
		}
		if len(files) > 0 {
			failed = append(failed, c.sendFiles(ctx, to, files, domain.Deref(it.Text))...)
		}
		if len(failed) > 0 {
			say("Not sent to " + name + ": " + strings.Join(failed, ", ") + ". Open Acorn to see it.")
		}
	}
}

// forgetTurns ends the marks of turns whose end Acorn may have missed.
func (s *Service) forgetTurns() {
	s.mu.Lock()
	all := s.turns
	s.turns = map[string][]chatTurn{}
	s.mu.Unlock()
	for _, turns := range all {
		for _, t := range turns {
			t.done()
		}
	}
}

// approvalRequested sends a card to the chats of the bot when the turn came
// from there, or when the channel sends every approval and no app is online.
func (s *Service) approvalRequested(ctx context.Context, ar domain.ApprovalRequest) {
	chans := s.chatsOf(ar.BotID)
	src, task := s.askedFrom(ctx, ar)
	if task != nil && task.OwnerID != ar.BotID {
		chans = append(s.chatsOf(task.OwnerID), chans...)
	}
	for _, r := range chans {
		if r.cameFrom(src) || r.chat().switches().SendApprovals && !s.AppOnline(ctx) {
			s.sendCard(ctx, r, ar)
		}
	}
}

// notification sends notify_user and routine notifications to the chats while
// no app is there to show them.
func (s *Service) notification(n domain.Notification) {
	if s.AppOnline(s.work) {
		return
	}
	for _, r := range s.chatsOf("") {
		// A note without a bot comes from Acorn itself (a full disk).
		on := r.chat().switches()
		if !on.SendNotifications || n.BotID != "" && r.BotID != n.BotID && !on.NotifyAllBots {
			continue
		}
		text := s.notificationText(n, on.NotifyAllBots)
		s.toChat(r.ID, false, func(ctx context.Context, m messenger, c chatClient) {
			for _, to := range m.chats() {
				if err := c.sendMarkdown(ctx, to, text); err != nil {
					s.Log.Warn("channels: notification not sent", "channel", r.ID, "err", err)
				}
			}
		})
	}
}

// cameFrom reports whether src is a chat of this channel.
func (r record) cameFrom(src *domain.MessageSource) bool {
	return src != nil && src.Kind == r.Kind && src.ChannelID == r.ID
}

// sourceOf returns the channel a thread item came through (nil: none).
func (s *Service) sourceOf(ctx context.Context, itemID string) *domain.MessageSource {
	if itemID == "" {
		return nil
	}
	it, err := s.Store.Item(ctx, itemID)
	if err != nil {
		return nil
	}
	switch it.Kind {
	case domain.KindTaskResults:
		// The bot answers a message of the channel after background tasks.
		var d domain.TaskResultsData
		_ = json.Unmarshal(it.Data, &d)
		return d.Source
	case domain.KindUserMessage:
		var d domain.UserMessageData
		_ = json.Unmarshal(it.Data, &d)
		return d.Source
	}
	return nil
}

// audience says whom a turn answers: the channel its message came from, or
// (toUser) the user in the app. ok is false for a background task: there the
// bot reports what came out.
func (s *Service) audience(t turnEvent) (src *domain.MessageSource, toUser, ok bool) {
	if _, err := s.Store.TaskByThread(s.ctx, t.ThreadID); err == nil {
		return nil, false, false
	}
	src = s.sourceOf(s.ctx, t.InputItemID)
	// Answers to what the user wrote in the app. What a routine has for the
	// user is a notification; the rest is not meant for them.
	toUser = src == nil && (t.Trigger == domain.TurnByUser || t.Trigger == domain.TurnByTaskResults) && (t.ForUser == nil || *t.ForUser)
	return src, toUser, true
}

// answerFor is what a chat gets when a turn has ended, in Markdown. origin:
// the turn's message came from that chat.
func (s *Service) answerFor(t turnEvent, origin bool) string {
	text := s.lastText(t, domain.KindAssistantMessage)
	switch {
	case t.Status == domain.TurnCancelled && origin:
		if text != "" {
			return text + "\n\n_Stopped._"
		}
		return "Stopped."
	case t.Status == domain.TurnError && origin:
		if msg := s.lastText(t, domain.KindError); msg != "" {
			return "The turn failed: " + msg
		}
		return "The turn failed."
	}
	return text
}

// lastText is the text of the last item of a kind in a turn.
func (s *Service) lastText(t turnEvent, kind domain.ItemKind) string {
	items, err := s.Store.TurnItems(s.work, t.ThreadID, t.TurnID)
	if err != nil {
		s.Log.Warn("channels: turn not read", "turn", t.TurnID, "err", err)
		return ""
	}
	for i := len(items) - 1; i >= 0; i-- {
		if text := strings.TrimSpace(domain.Deref(items[i].Text)); items[i].Kind == kind && text != "" {
			return text
		}
	}
	return ""
}

// askedFrom returns the channel whose message led to an approval, and the
// background task that needs it. A task belongs to its owner's chat, whoever
// does the work.
func (s *Service) askedFrom(ctx context.Context, ar domain.ApprovalRequest) (src *domain.MessageSource, task *domain.Task) {
	if t, err := s.Store.TaskByThread(ctx, ar.ThreadID); err == nil {
		return t.Origin.Source, &t
	}
	if ar.TurnID != "" {
		if turn, err := s.Store.Turn(ctx, ar.TurnID); err == nil {
			src = s.sourceOf(ctx, turn.InputItemID)
		}
	}
	return src, nil
}

// notificationText is a notification in Markdown, with the bot's name when
// several bots write to the chat.
func (s *Service) notificationText(n domain.Notification, name bool) string {
	md := "🔔 **" + strings.ReplaceAll(n.Title, "*", "") + "**"
	if n.BotID != "" && name {
		md += " · " + s.botName(s.work, n.BotID)
	}
	if body := strings.TrimSpace(n.Body); body != "" {
		md += "\n\n" + body
	}
	return md
}
