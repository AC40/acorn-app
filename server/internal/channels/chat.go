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

type messenger interface {
	part
	words() chatWords
	switches() *ChatSwitches
	link() *linkCode
	chats() []place
	unlink(id string) (bool, error)
	origin(src *domain.MessageSource) place
	noteSecret(card place) bool
	working(s *Service, id string, at place) (done func())
	open(ctx context.Context, s *Service, silent bool) (chatClient, error)
}

type chatClient interface {
	say(ctx context.Context, to place, text string) error
	sendMarkdown(ctx context.Context, to place, md string) error
	sendCard(ctx context.Context, to place, c *card) (place, error)
	closeCard(ctx context.Context, at place, c *card) error
	human(err error) string
}

type fileClient interface {
	sendFiles(ctx context.Context, to place, files []domain.Upload, comment string) (failed []string)
}

type chatWords struct {
	name  string
	reply string
	stop  string
	link  string
}

func (w chatWords) secretCardMarker() string {
	return "Do not send it here: " + w.name + " keeps your messages."
}

type place struct{ Chat, Thread, Message string }

func linkedTo(m messenger, at place) bool {
	return slices.ContainsFunc(m.chats(), func(p place) bool { return p.Chat == at.Chat })
}

type ChatSwitches struct {
	MirrorAll         bool `json:"mirrorAll"`
	SendApprovals     bool `json:"sendApprovals"`
	SendNotifications bool `json:"sendNotifications"`
	NotifyAllBots     bool `json:"notifyAllBots"`
}

func (c *ChatSwitches) switches() *ChatSwitches { return c }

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

func set[T any](dst, v *T) {
	if v != nil {
		*dst = *v
	}
}

type linkCode struct {
	LinkCode    string    `json:"linkCode,omitempty"`
	LinkExpires time.Time `json:"linkExpires,omitempty"`
}

const linkTTL = 30 * time.Minute

func newLinkCode() linkCode { return linkCode{randomCode(12), domain.Now().Add(linkTTL)} }

func (l *linkCode) link() *linkCode { return l }

func (l linkCode) takes(code string) bool {
	return l.LinkCode != "" && l.LinkCode == code && domain.Now().Before(l.LinkExpires)
}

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

func randomCode(n int) string {
	const alphabet = "abcdefghijkmnpqrstuvwxyz23456789"
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

type LinkedChatInfo struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	LinkedAt time.Time `json:"linkedAt"`
}

func (r *record) chat() messenger {
	m, _ := r.part().(messenger)
	return m
}

func (s *Service) chatsOf(botID string) []record {
	if !s.featureOn() {
		return nil
	}
	return slices.DeleteFunc(s.all(), func(r record) bool {
		return !r.Enabled || botID != "" && r.BotID != botID || r.chat() == nil || len(r.chat().chats()) == 0
	})
}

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

func (s *Service) refuse(who string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.refused[who]) < 10*time.Minute {
		return false
	}
	s.refused[who] = time.Now()
	return true
}

type chatMessage struct {
	text      string
	forwarded string
	files     func() ([]domain.AttachmentRef, []string)
	source    domain.MessageSource
}

func (s *Service) deliver(ctx context.Context, r record, m chatMessage, takes string, say func(string)) {
	atts, problems := m.files()
	in := engine.MessageInput{Text: m.text, Attachments: atts, Source: &m.source}
	if m.forwarded != "" {
		in.Text = strings.TrimSpace(m.text + "\n\nThe user forwards this message of somebody else:\n\n" + m.forwarded)
		in.NotTypedByUser, in.WordsOfOthersIn = true, "A forwarded message"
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

func (s *Service) openTasks(ctx context.Context, botID string) []domain.Task {
	ts, err := s.Engine.Tasks(ctx, store.TaskFilter{OwnerID: botID, States: []domain.TaskState{domain.TaskQueued, domain.TaskRunning}, OldestFirst: true})
	if err != nil {
		s.Log.Warn("channels: tasks not read", "err", err)
	}
	return slices.DeleteFunc(ts, func(t domain.Task) bool { return t.GroupID != nil })
}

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

type chatTurn struct {
	channelID string
	to        []place
	origin    bool
	done      func()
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
				continue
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
	online := s.AppOnline(s.finishing)
	for _, turn := range turns {
		if turn.origin || !online {
			s.sendAnswer(t, turn, online)
		}
		turn.done()
	}
}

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

func (s *Service) notification(n domain.Notification) {
	if s.AppOnline(s.finishing) {
		return
	}
	for _, r := range s.chatsOf("") {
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

func (r record) cameFrom(src *domain.MessageSource) bool {
	return src != nil && src.Kind == r.Kind && src.ChannelID == r.ID
}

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

func (s *Service) audience(t turnEvent) (src *domain.MessageSource, toUser, ok bool) {
	if _, err := s.Store.TaskByThread(s.accepting, t.ThreadID); err == nil {
		return nil, false, false
	}
	src = s.sourceOf(s.accepting, t.InputItemID)
	toUser = src == nil && (t.Trigger == domain.TurnByUser || t.Trigger == domain.TurnByTaskResults) && (t.ForUser == nil || *t.ForUser)
	return src, toUser, true
}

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

func (s *Service) lastText(t turnEvent, kind domain.ItemKind) string {
	items, err := s.Store.TurnItems(s.finishing, t.ThreadID, t.TurnID)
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

func (s *Service) notificationText(n domain.Notification, name bool) string {
	md := "🔔 **" + strings.ReplaceAll(n.Title, "*", "") + "**"
	if n.BotID != "" && name {
		md += " · " + s.botName(s.finishing, n.BotID)
	}
	if body := strings.TrimSpace(n.Body); body != "" {
		md += "\n\n" + body
	}
	return md
}
