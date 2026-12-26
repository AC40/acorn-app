package domain

import "time"

// ChiefSettings make a bot the user's chief of staff: it keeps a list of open
// work (when WorkList is on), writes one brief a day, and interrupts rarely.
type ChiefSettings struct {
	BotID    string `json:"botId"`
	On       bool   `json:"on"`
	WorkList bool   `json:"workList"`
	// BriefAt, QuietFrom and QuietTo are "15:04" in the user's time zone.
	BriefAt string `json:"briefAt"`
	// Budget is how many interruptions a day may have.
	Budget    int    `json:"budget"`
	QuietFrom string `json:"quietFrom"`
	QuietTo   string `json:"quietTo"`
}

// Who has to do a piece of work.
const (
	WorkOfUser  = "user"
	WorkOfOther = "other"
	WorkOfBot   = "bot"
)

// States of a piece of work.
const (
	WorkOpen    = "open"
	WorkDone    = "done"
	WorkDropped = "dropped"
)

// WorkBy says who put work on the list.
type WorkBy string

const (
	WorkByChat WorkBy = "chat" // the user said it
	WorkByUser WorkBy = "user" // the user typed it into the list
	// WorkByChatFacts: the user said it, and the bot added facts that can be
	// from others.
	WorkByChatFacts WorkBy = "chat_facts"
	WorkByOthers    WorkBy = "others"
)

// WorkSource is where work, or a claim about it, comes from. Who may change the
// work follows from By and Senders. The apps get it as text.
type WorkSource struct {
	By WorkBy `json:"by,omitempty"`
	// Senders are the addresses of all whose mails it came from.
	Senders []string `json:"senders,omitempty"`
	// Label says what the bot had read, for people, when no senders are known.
	Label string `json:"label,omitempty"`
}

// IsZero: there is no source.
func (s WorkSource) IsZero() bool { return s.By == "" }

// String is the source for people.
func (s WorkSource) String() string {
	switch {
	case s.By == WorkByChatFacts:
		return "a chat with the user, with details that can be from others"
	case s.By != WorkByOthers:
		return string(s.By)
	case len(s.Senders) > 0:
		return MailFrom(s.Senders)
	}
	return s.Label
}

// MarshalText writes it for the apps.
func (s WorkSource) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// UnmarshalText is for programs that read the answers of the server. The text is
// a label there too, so it gives nobody a right.
func (s *WorkSource) UnmarshalText(b []byte) error {
	*s = WorkSource{By: WorkByOthers, Label: string(b)}
	return nil
}

// What a mail that somebody else wrote made of open work.
const (
	ClaimedDone = "done"  // a known sender says it is over; the next brief asks the user
	ClaimAsked  = "asked" // the user was asked
)

// WorkItem is one open thing: a promise, a deadline, a thing somebody waits
// for.
type WorkItem struct {
	ID    string `json:"id"`
	BotID string `json:"botId"`
	What  string `json:"what"`
	// Who is the other person: the one who waits, or the one who has to act.
	Who   string     `json:"who,omitempty"`
	Owner string     `json:"owner"`
	Due   *time.Time `json:"due,omitempty"`
	// DayOnly: only the day of Due is known.
	DayOnly bool   `json:"dayOnly,omitempty"`
	Note    string `json:"note,omitempty"`
	// Claim is what others say about work of the user: it is kept apart from
	// the user's own words. ClaimFrom says where the bot read it, also when a
	// change that it led to is in the other fields.
	Claim     string     `json:"claim,omitempty"`
	ClaimFrom WorkSource `json:"claimFrom,omitzero"`
	// ClaimState is "done" when a known sender says that it is over, and
	// "asked" when a brief has asked the user about that.
	ClaimState string     `json:"claimState,omitempty"`
	Source     WorkSource `json:"source"`
	State      string     `json:"state"`
	// Closed says how it ended.
	Closed    string     `json:"closed,omitempty"`
	ClosedAt  *time.Time `json:"closedAt,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
	// ChangedBy is who made the last change.
	ChangedBy string `json:"-"`
}

// Who changes work.
const (
	ChangedByChat = "chat" // the bot, in its chat with the user
	ChangedByUser = "user" // the user, in the app
	ChangedByRun  = "run"  // a run in the background
)

// What became of something the bot wanted to tell at once.
const (
	ToldSent = "sent"  // the user was interrupted
	ToldHeld = "held"  // it waits for the brief
	ToldDone = "brief" // it was in a brief
)

// Feedback on something the user was told.
const (
	FeedbackNotUseful = "not_useful"
	FeedbackSooner    = "sooner"
	FeedbackAlways    = "always"
	FeedbackNote      = "note" // a lesson in the user's own words
)

// Told is one thing the bot told the user, or wanted to.
type Told struct {
	ID       string     `json:"id"`
	BotID    string     `json:"botId"`
	Title    string     `json:"title"`
	Text     string     `json:"text"`
	WhyNow   string     `json:"whyNow"`
	WorkID   string     `json:"workId,omitempty"`
	ActBy    *time.Time `json:"actBy,omitempty"`
	State    string     `json:"state"`
	Reason   string     `json:"reason,omitempty"` // why it was held
	Reminder bool       `json:"reminder,omitempty"`
	Feedback string     `json:"feedback,omitempty"`
	ItemID   string     `json:"itemId,omitempty"`
	At       time.Time  `json:"at"`
}

// Lesson is what the user said about being told things. Only they make one.
type Lesson struct {
	ID        string    `json:"id"`
	BotID     string    `json:"botId"`
	Kind      string    `json:"kind"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
}

// Letter is a mail as the brief gets it.
type Letter struct {
	// Forged: the mail server of the user says that the sender is not who the
	// mail says it is.
	Forged                      bool
	ID, From, To, Subject, Text string
	At                          time.Time
	Sent                        bool
}
