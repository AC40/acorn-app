package domain

import "time"

type ChiefSettings struct {
	BotID     string `json:"botId"`
	On        bool   `json:"on"`
	WorkList  bool   `json:"workList"`
	BriefAt   string `json:"briefAt"`
	Budget    int    `json:"budget"`
	QuietFrom string `json:"quietFrom"`
	QuietTo   string `json:"quietTo"`
}

const (
	WorkOfUser  = "user"
	WorkOfOther = "other"
	WorkOfBot   = "bot"
)

const (
	WorkOpen    = "open"
	WorkDone    = "done"
	WorkDropped = "dropped"
)

type WorkBy string

const (
	WorkByChat      WorkBy = "chat"
	WorkByUser      WorkBy = "user"
	WorkByChatFacts WorkBy = "chat_facts"
	WorkByOthers    WorkBy = "others"
)

type WorkSource struct {
	By             WorkBy   `json:"by,omitempty"`
	Senders        []string `json:"senders,omitempty"`
	UntrustedLabel string   `json:"label,omitempty"`
}

func (s WorkSource) IsZero() bool { return s.By == "" }

func (s WorkSource) String() string {
	switch {
	case s.By == WorkByChatFacts:
		return "a chat with the user, with details that can be from others"
	case s.By != WorkByOthers:
		return string(s.By)
	case len(s.Senders) > 0:
		return MailFromAddresses(s.Senders)
	}
	return s.UntrustedLabel
}

func (s WorkSource) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

func (s *WorkSource) UnmarshalText(b []byte) error {
	*s = WorkSource{By: WorkByOthers, UntrustedLabel: string(b)}
	return nil
}

const (
	ClaimedDone = "done"
	ClaimAsked  = "asked"
)

type WorkItem struct {
	ID         string     `json:"id"`
	BotID      string     `json:"botId"`
	What       string     `json:"what"`
	Who        string     `json:"who,omitempty"`
	Owner      string     `json:"owner"`
	Due        *time.Time `json:"due,omitempty"`
	DayOnly    bool       `json:"dayOnly,omitempty"`
	Note       string     `json:"note,omitempty"`
	Claim      string     `json:"claim,omitempty"`
	ClaimFrom  WorkSource `json:"claimFrom,omitzero"`
	ClaimState string     `json:"claimState,omitempty"`
	Source     WorkSource `json:"source"`
	State      string     `json:"state"`
	Closed     string     `json:"closed,omitempty"`
	ClosedAt   *time.Time `json:"closedAt,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
	ChangedBy  string     `json:"-"`
}

const (
	ChangedByChat = "chat"
	ChangedByUser = "user"
	ChangedByRun  = "run"
)

const (
	ToldSent = "sent"
	ToldHeld = "held"
	ToldDone = "brief"
)

const (
	FeedbackNotUseful = "not_useful"
	FeedbackSooner    = "sooner"
	FeedbackAlways    = "always"
	FeedbackNote      = "note"
)

type Told struct {
	ID       string     `json:"id"`
	BotID    string     `json:"botId"`
	Title    string     `json:"title"`
	Text     string     `json:"text"`
	WhyNow   string     `json:"whyNow"`
	WorkID   string     `json:"workId,omitempty"`
	ActBy    *time.Time `json:"actBy,omitempty"`
	State    string     `json:"state"`
	Reason   string     `json:"reason,omitempty"`
	Reminder bool       `json:"reminder,omitempty"`
	Feedback string     `json:"feedback,omitempty"`
	ItemID   string     `json:"itemId,omitempty"`
	At       time.Time  `json:"at"`
}

type Lesson struct {
	ID        string    `json:"id"`
	BotID     string    `json:"botId"`
	Kind      string    `json:"kind"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
}

type Letter struct {
	Forged                      bool
	ID, From, To, Subject, Text string
	At                          time.Time
	Sent                        bool
}
