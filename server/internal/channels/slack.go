package channels

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"acorn/internal/domain"
)

// A Slack channel is a Slack app of the user's own workspace. Acorn opens the
// connection (Socket Mode), so Slack needs no public address of the server.
// One Slack user is linked; what others write to the app goes nowhere.

// slackConfig is the stored setup and state of a Slack channel.
type slackConfig struct {
	BotTokenSecret string `json:"botTokenSecret"`
	AppTokenSecret string `json:"appTokenSecret"`
	Team           string `json:"team,omitempty"`
	TeamID         string `json:"teamId,omitempty"`
	BotName        string `json:"botName,omitempty"`
	BotUserID      string `json:"botUserId,omitempty"`
	AppID          string `json:"appId,omitempty"` // known after the first connection

	User *slackUser `json:"user,omitempty"`
	linkCode
	ChatSwitches

	// Seen are the last messages taken, by timestamp. Slack may send an event
	// again, and after a pause Acorn reads the history.
	Seen []string `json:"seen,omitempty"`
	// ReadTo is the newest message with nothing unread before it, Threads are
	// the threads in which the user wrote last.
	ReadTo  string   `json:"readTo,omitempty"`
	Threads []string `json:"threads,omitempty"`
	// SecretCards are cards that asked for a secret. A reply to one is most
	// likely the secret, also when the card has ended.
	SecretCards []string `json:"secretCards,omitempty"`
}

// slackUser is the linked user and the direct message with them.
type slackUser struct {
	ID       string    `json:"id"`
	Channel  string    `json:"channel"`
	LinkedAt time.Time `json:"linkedAt"`
}

func (t *slackConfig) clone() *slackConfig {
	if t == nil {
		return nil
	}
	c := *t
	if t.User != nil {
		u := *t.User
		c.User = &u
	}
	c.Seen, c.Threads = slices.Clone(t.Seen), slices.Clone(t.Threads)
	c.SecretCards = slices.Clone(t.SecretCards)
	return &c
}

// identify notes which app the tokens belong to, and reports whether something
// changed. The direct message with the user is not there in another app.
func (t *slackConfig) identify(me slackAuth) bool {
	if t.Team == me.Team && t.TeamID == me.TeamID && t.BotName == me.User && t.BotUserID == me.UserID {
		return false
	}
	if t.TeamID != me.TeamID || t.BotUserID != me.UserID {
		t.forgetUser()
		t.AppID = ""
	}
	t.Team, t.TeamID, t.BotName, t.BotUserID = me.Team, me.TeamID, me.User, me.UserID
	return true
}

// forgetUser forgets the user, and what was read from them.
func (t *slackConfig) forgetUser() {
	t.User, t.Seen, t.ReadTo, t.Threads, t.SecretCards = nil, nil, "", nil, nil
}

// linked reports whether a message or press is from the linked user, in the
// direct message with them.
func (t *slackConfig) linked(user, channel string) bool {
	return t.User != nil && t.User.ID == user && t.User.Channel == channel
}

func (t *slackConfig) words() chatWords {
	return chatWords{name: "Slack", reply: "Reply in the thread of this message", stop: "“stop”",
		link: "No Slack user is linked yet. Send the code to the app in Slack first."}
}

func (t *slackConfig) chats() []place {
	if t.User == nil {
		return nil
	}
	return []place{{Chat: t.User.Channel}}
}

func (t *slackConfig) unlink(userID string) (bool, error) {
	if t.User == nil || t.User.ID != userID {
		return false, nil
	}
	t.forgetUser()
	return true, nil
}

func (t *slackConfig) origin(src *domain.MessageSource) place { return readSlackRef(src.Ref) }

func (t *slackConfig) noteSecret(card place) bool {
	t.SecretCards = keepLast(append(t.SecretCards, card.Message), slackSeen)
	return true
}

func (t *slackConfig) test(ctx context.Context, s *Service, r record) (bool, string) {
	return testChat(ctx, s, r)
}

// open returns the client. Slack knows no silent messages.
func (t *slackConfig) open(ctx context.Context, s *Service, _ bool) (chatClient, error) {
	return t.client(ctx, s)
}

// working puts the eyes on the message that a turn answers. Slack has no
// "typing…" for apps like this one.
func (t *slackConfig) working(s *Service, id string, at place) (done func()) {
	eyes := func(on bool) {
		s.toChat(id, false, func(ctx context.Context, _ messenger, c chatClient) { _ = c.(*slackClient).seen(ctx, at, on) })
	}
	eyes(true)
	return func() { eyes(false) }
}

func (t *slackConfig) client(ctx context.Context, s *Service) (*slackClient, error) {
	bot, err := s.secretValue(ctx, t.BotTokenSecret)
	if err != nil {
		return nil, err
	}
	app, err := s.secretValue(ctx, t.AppTokenSecret)
	return s.slackClient(bot, app), err
}

func (s *Service) slackClient(bot, app string) *slackClient {
	return &slackClient{http: s.http, base: s.SlackURL, botToken: bot, appToken: app, log: s.Log}
}

// --- the connection ---

// slackRunner keeps the connection of one channel.
type slackRunner struct {
	s  *Service
	id string
	// jobs is what came in. It is taken one after the other: Slack wants an
	// answer to each frame within three seconds, and a file can take longer.
	jobs chan func()
	// caughtUp: all that was written before the newest message of this
	// connection was read. Only jobs use it.
	caughtUp bool
	fails    int // rounds in a row that ended with a fault
	crowded  int // connections in a row that were not the only one of the app
}

// run keeps a Socket Mode connection open until ctx ends.
func (t *slackConfig) run(ctx context.Context, s *Service, id string, _ <-chan struct{}) {
	run := &slackRunner{s: s, id: id, jobs: make(chan func(), 256)}
	worker := make(chan struct{})
	s.wg.Go(func() {
		defer close(worker)
		for job := range run.jobs {
			run.do(job)
		}
	})
	// Slack was told that these have arrived, and does not send them again. The
	// next runner waits: two at once would take the same message twice.
	defer func() { close(run.jobs); <-worker }()
	for ctx.Err() == nil {
		problem := run.round(ctx)
		if ctx.Err() != nil {
			return
		}
		wait := time.Second
		if problem != "" {
			run.fails++
			wait = backoff(run.fails)
			s.setStatus(id, StateError, problem)
		}
		if !sleep(ctx, wait) {
			return
		}
	}
}

// round holds one connection to its end. It returns what is wrong, for the
// user, or "" when a new connection is due.
func (run *slackRunner) round(ctx context.Context) (problem string) {
	s, id := run.s, run.id
	r, ok := s.get(id)
	if !ok {
		return "The channel was removed."
	}
	c, err := r.Slack.client(ctx, s)
	if err != nil {
		return "No Slack token: " + err.Error() + "."
	}
	me, err := c.authTest(ctx)
	if err != nil {
		return slackHuman(err, "bot token")
	}
	if _, err := s.update(ctx, id, true, func(r *record) bool { return r.Slack.identify(me) }); err != nil {
		return "Acorn could not save what Slack says about the app: " + err.Error() + "."
	}
	address, err := c.openSocket(ctx)
	if err != nil {
		return slackHuman(err, "app-level token")
	}
	began := time.Now()
	reason, err := run.connection(ctx, c, address)
	if time.Since(began) > time.Minute {
		run.fails = 0
	}
	switch {
	case reason == "link_disabled":
		return "Socket Mode is off in the Slack app. Turn it on at api.slack.com/apps › your app › Socket Mode."
	case err == nil:
		return "" // Slack renews connections every few hours
	case run.fails == 0:
		run.fails++ // once is no reason to tell the user
		return ""
	}
	return "The connection to Slack ended: " + err.Error()
}

func (run *slackRunner) do(job func()) {
	defer func() {
		if v := recover(); v != nil {
			run.s.Log.Error("channels: slack message panicked", "channel", run.id, "panic", v)
		}
	}()
	job()
}

// slackPing is how often a quiet connection is checked.
const slackPing = 30 * time.Second

// connection reads one connection to its end. reason is what Slack says when
// it is the one to end it.
func (run *slackRunner) connection(ctx context.Context, c *slackClient, address string) (reason string, err error) {
	s, id := run.s, run.id
	conn, err := c.dial(ctx, address)
	if err != nil {
		return "", err
	}
	defer conn.CloseNow()
	ctx, end := context.WithCancelCause(ctx)
	defer end(nil)
	s.wg.Go(func() { // a connection that died without a word
		for sleep(ctx, slackPing) {
			pctx, done := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Ping(pctx)
			done()
			if err != nil {
				end(errors.New("it does not answer any more"))
				return
			}
		}
	})
	for {
		_, raw, err := conn.Read(ctx)
		if why := context.Cause(ctx); why != nil {
			return "", why
		}
		if err != nil {
			return "", err
		}
		var e slackEnvelope
		if json.Unmarshal(raw, &e) != nil {
			continue
		}
		if e.EnvelopeID != "" {
			if err := conn.Write(ctx, websocket.MessageText, domain.MustJSON(map[string]string{"envelope_id": e.EnvelopeID})); err != nil {
				return "", err
			}
		}
		// What has begun is finished, also when the runner is stopped.
		switch e.Type {
		case "hello":
			if err := run.hello(ctx, e); err != nil {
				return "", err
			}
			run.jobs <- func() {
				if err := run.catchUp(s.work, c); err != nil {
					end(fmt.Errorf("what you wrote meanwhile could not be read: %w", err))
				}
			}
		case "events_api":
			var p struct {
				Event slackMessage `json:"event"`
			}
			if json.Unmarshal(e.Payload, &p) == nil && p.Event.Type == "message" && p.Event.ChannelType == "im" {
				run.jobs <- func() { run.take(s.work, c, p.Event) }
			}
		case "interactive":
			var p slackPress
			if json.Unmarshal(e.Payload, &p) == nil && p.Type == "block_actions" && len(p.Actions) > 0 {
				run.jobs <- func() { s.handleSlackPress(s.work, id, c, p) }
			}
		case "disconnect":
			return e.Reason, nil
		}
	}
}

// hello notes what Slack says when a connection begins.
func (run *slackRunner) hello(ctx context.Context, e slackEnvelope) error {
	r, err := run.s.update(ctx, run.id, true, func(r *record) bool {
		changed := r.Slack.AppID != e.Info.AppID
		r.Slack.AppID = e.Info.AppID
		return changed
	})
	if err != nil {
		return err
	}
	// Right after a break Slack may still count the old connection.
	if run.crowded++; e.Connections <= 1 {
		run.crowded = 0
	}
	switch {
	case run.crowded > 1:
		run.s.setStatus(run.id, StateError, "Another program uses this Slack app, and gets some of its messages. Stop it, or make a new app for Acorn.")
	case r.Slack.User == nil:
		run.s.setStatus(run.id, StateNeedsLink, "Send the code to the app in Slack to link your account.")
	default:
		run.s.setStatus(run.id, StateConnected, "")
	}
	return nil
}

// take handles a message that has just come in.
func (run *slackRunner) take(ctx context.Context, c *slackClient, m slackMessage) {
	if !run.s.handleSlackMessage(ctx, run.id, c, m) || ctx.Err() != nil {
		return // when the server stops, the history brings it again
	}
	_, err := run.s.update(ctx, run.id, false, func(r *record) bool {
		t := r.Slack
		t.Seen = keepLast(append(t.Seen, m.TS), slackSeen)
		if run.caughtUp {
			t.ReadTo = max(t.ReadTo, m.TS)
		}
		if m.ThreadTS != "" {
			t.Threads = keepLast(append(slices.DeleteFunc(t.Threads, func(x string) bool { return x == m.ThreadTS }), m.ThreadTS), slackThreads)
		}
		return true
	})
	if err != nil {
		run.s.Log.Error("channels: Slack message not marked as read", "channel", run.id, "err", err)
	}
}

// catchUp takes what the linked user wrote while Acorn was not connected, at
// most a day back (as long as Telegram keeps messages).
func (run *slackRunner) catchUp(ctx context.Context, c *slackClient) error {
	run.caughtUp = false
	r, ok := run.s.get(run.id)
	if !ok {
		return nil
	}
	if r.Slack.User == nil {
		run.caughtUp = true // the user is linked later; what was before that is not for Acorn
		return nil
	}
	t, channel := r.Slack, r.Slack.User.Channel
	day := fmt.Sprintf("%d.000000", domain.Now().Add(-24*time.Hour).Unix())
	since := max(t.ReadTo, day)
	// The whole day: a message from before the break can have new replies, and
	// only its thread holds them.
	list, err := c.history(ctx, channel, day)
	if err != nil {
		return err
	}
	threads := t.Threads
	for _, m := range list {
		threads = slices.DeleteFunc(threads, func(x string) bool { return x == m.TS })
		if m.LatestReply > since {
			threads = append(threads, m.TS)
		}
	}
	for _, thread := range threads {
		replies, err := c.replies(ctx, channel, thread, since)
		if isSlackError(err, "thread_not_found") {
			continue // the user deleted it
		}
		if err != nil {
			return err
		}
		list = append(list, replies...)
	}
	slices.SortStableFunc(list, func(a, b slackMessage) int { return cmp.Compare(a.TS, b.TS) })
	for _, m := range list {
		m.Channel = channel
		if m.TS > since && m.User == t.User.ID {
			run.take(ctx, c, m)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	run.caughtUp = true
	if len(list) == 0 {
		return nil
	}
	_, err = run.s.update(ctx, run.id, false, func(r *record) bool {
		to := max(r.Slack.ReadTo, list[len(list)-1].TS)
		changed := to != r.Slack.ReadTo
		r.Slack.ReadTo = to
		return changed
	})
	return err
}

// slackHuman turns an API error into a sentence for the app. token names the
// token the call used.
func slackHuman(err error, token string) string {
	var se *slackError
	if !errors.As(err, &se) {
		return "Cannot reach Slack: " + err.Error()
	}
	switch se.Code {
	case "invalid_auth", "not_authed", "token_revoked", "token_expired", "not_allowed_token_type":
		return "Slack does not accept the " + token + ". Copy it again from your app at api.slack.com/apps."
	case "account_inactive":
		return "The app was removed from the Slack workspace. Install it again at api.slack.com/apps."
	case "ratelimited":
		return "Slack asks Acorn to slow down; it tries again soon."
	case "missing_scope":
		return "The Slack app misses the permission " + cmp.Or(se.Needed, "it needs") + ". Add it at api.slack.com/apps and install the app again."
	case "messages_tab_disabled":
		return "The Slack app takes no messages. Turn on the Messages Tab at api.slack.com/apps › your app › App Home."
	}
	return "Slack answered: " + se.Code + "."
}

// --- messages from Slack ---

// slackSeen and slackThreads are how many timestamps are kept.
const (
	slackSeen    = 200
	slackThreads = 20
)

// handleSlackMessage takes a message, or leaves it. It reports whether the
// linked user wrote it.
func (s *Service) handleSlackMessage(ctx context.Context, id string, c *slackClient, m slackMessage) bool {
	r, ok := s.get(id)
	if !ok || m.User == "" || m.BotID != "" || m.User == r.Slack.BotUserID ||
		!slices.Contains([]string{"", "file_share", "thread_broadcast"}, m.Subtype) || slices.Contains(r.Slack.Seen, m.TS) {
		return false // edits, deletions, what the app itself wrote, repeats
	}
	if m.ThreadTS == m.TS {
		m.ThreadTS = "" // the first message of a thread stands outside of it
	}
	t, to := r.Slack, m.place()
	text, shared := slackText(m.Text), sharedText(m)
	say := func(msg string) { _ = c.say(ctx, to, msg) }
	if t.takes(linkWord(text)) {
		s.linkSlack(ctx, r, c, m)
		return false
	}
	if !t.linked(m.User, m.Channel) {
		if s.refuse(id + ":" + m.User) {
			say("This app is private.")
		}
		return false
	}
	files := sync.OnceValues(func() ([]domain.AttachmentRef, []string) { return s.slackFiles(ctx, c, m) })

	// An answer to a question card, in the card's thread.
	if m.ThreadTS != "" {
		s.awaitCard(id) // one may be on its way
		if r, ok = s.get(id); !ok {
			return true
		}
		if slices.Contains(r.Slack.SecretCards, m.ThreadTS) {
			say(notPassedOn)
			return true
		}
		if s.repliedToCard(ctx, id, place{Chat: m.Channel, Message: m.ThreadTS}, text, files, say, t.words()) {
			return true
		}
	}
	if len(m.Files) == 0 && shared == "" {
		// Slack keeps "/stop" for its own commands, so plain words do it.
		if s.command(ctx, r, strings.TrimPrefix(strings.ToLower(strings.TrimSpace(text)), "/"), c, to) {
			return true
		}
	}
	s.deliver(ctx, r, chatMessage{text: text, forwarded: shared, files: files, source: domain.MessageSource{Kind: r.Kind, ChannelID: id, Ref: slackRef(to)}},
		"Acorn takes text and files.", say)
	return true
}

// linkSlack links the user who sent the code. An earlier one is replaced.
func (s *Service) linkSlack(ctx context.Context, r record, c *slackClient, m slackMessage) {
	id := r.ID
	// The answer goes first: when it does not arrive, the two tokens are not
	// of the same app.
	err := c.say(ctx, place{Chat: m.Channel}, "Linked to Acorn. Messages you send here go to "+s.botName(ctx, r.BotID)+
		". Write “stop” to stop what it is doing, “tasks” to see its background tasks.")
	if err != nil {
		msg := slackHuman(err, "bot token")
		if isSlackError(err, "channel_not_found", "not_in_channel") {
			msg = "The two tokens belong to different Slack apps. Copy both from the same app."
		}
		s.setStatus(id, StateError, msg)
		return
	}
	_, err = s.update(ctx, id, true, func(r *record) bool {
		r.Slack.User = &slackUser{ID: m.User, Channel: m.Channel, LinkedAt: domain.Now()}
		r.Slack.linkCode = linkCode{}
		// What came before was not for Acorn. The cards that asked for a secret
		// stay: it can be the same user, who still sees them.
		r.Slack.Seen, r.Slack.ReadTo, r.Slack.Threads = []string{m.TS}, m.TS, nil
		return true
	})
	if err == nil {
		s.setStatus(id, StateConnected, "")
	}
}

// linkWord is the code in "link abc…" or "abc…".
func linkWord(text string) string {
	f := strings.Fields(strings.ToLower(text))
	if len(f) == 2 && f[0] == "link" {
		return f[1]
	}
	if len(f) == 1 {
		return f[0]
	}
	return ""
}

// slackRef is the address of a message in a MessageSource:
// "channel:message" or "channel:message:thread".
func slackRef(at place) string {
	ref := at.Chat + ":" + at.Message
	if at.Thread != "" {
		ref += ":" + at.Thread
	}
	return ref
}

func readSlackRef(ref string) place {
	p := append(strings.Split(ref, ":"), "", "")
	return place{Chat: p[0], Message: p[1], Thread: p[2]}
}

// sharedText is what others wrote in messages the user passes on.
func sharedText(m slackMessage) string {
	var out []string
	for _, a := range m.Attachments {
		if !a.IsShare {
			continue // the preview of a link, which Slack adds by itself
		}
		text := slackText(cmp.Or(a.Text, a.Fallback))
		if text == "" {
			continue
		}
		if a.AuthorName != "" {
			text = a.AuthorName + ": " + text
		}
		out = append(out, text)
	}
	return strings.Join(out, "\n\n")
}

// slackMark is <https://…|label>, <@U123>, <#C123|name> or <!here>.
var slackMark = regexp.MustCompile(`<([^<>|]+)(?:\|([^<>]*))?>`)

var slackUnescape = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")

// slackText turns the text of a Slack message into plain Markdown.
func slackText(s string) string {
	s = slackMark.ReplaceAllStringFunc(s, func(all string) string {
		m := slackMark.FindStringSubmatch(all)
		what, label := m[1], m[2]
		switch {
		case strings.HasPrefix(what, "@"), strings.HasPrefix(what, "#"):
			return what[:1] + strings.TrimLeft(cmp.Or(label, what[1:]), "@#")
		case strings.HasPrefix(what, "!"):
			return cmp.Or(label, "@"+what[1:])
		case strings.HasPrefix(what, "mailto:"), strings.HasPrefix(what, "tel:"):
			_, address, _ := strings.Cut(what, ":")
			return cmp.Or(label, address)
		case label == "" || strings.HasSuffix(strings.TrimSuffix(what, "/"), "://"+strings.TrimSuffix(label, "/")) || label == what:
			return what
		}
		return "[" + label + "](" + what + ")"
	})
	return slackUnescape.Replace(s)
}

// slackFiles downloads the files of a message into uploads.
func (s *Service) slackFiles(ctx context.Context, c *slackClient, m slackMessage) (out []domain.AttachmentRef, problems []string) {
	for _, f := range m.Files {
		name := cmp.Or(f.Name, f.Title, "file")
		if f.IsExternal {
			problems = append(problems, name+" is only a link to another service")
			continue
		}
		if f.Size > maxSlackFile {
			problems = append(problems, name+" is larger than 20 MB")
			continue
		}
		b, err := c.download(ctx, cmp.Or(f.Download, f.URL))
		if err != nil {
			problems = append(problems, name+": "+err.Error())
			continue
		}
		ref, err := s.saveUpload(ctx, name, f.MimeType, b)
		if err != nil {
			problems = append(problems, name+": "+err.Error())
			continue
		}
		out = append(out, ref)
	}
	return out, problems
}
