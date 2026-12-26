package domain

import (
	"strconv"
	"strings"
)

// Session names one of the sessions of a bot: each has a brain of its own and
// remembers for itself what it has read.
type Session struct {
	BotID string
	Kind  SessionKind
	// ID is the group, routine, side chat or task, or the number of the front
	// session; "" for the chat.
	ID string
}

// SessionKind is what a session is for.
type SessionKind int

const (
	SessionChat    SessionKind = iota // the bot's own chat
	SessionGroup                      // its part in a group
	SessionTask                       // a background task
	SessionRoutine                    // a run of a routine beside the chat
	SessionSide                       // a side chat
	SessionFront                      // answers in the chat while it works

	// These two never run. What was read is kept under them until a session
	// takes it over.
	SessionPrompt      // where the prompt of a routine was written; it has no bot
	SessionBeforeFresh // the chat before its fresh start
)

// ChatSession is the session of a bot's own chat.
func ChatSession(botID string) Session { return Session{BotID: botID} }

// GroupSession is the session of a bot in a group, or of its own chat when
// groupID is "".
func GroupSession(botID, groupID string) Session {
	if groupID == "" {
		return ChatSession(botID)
	}
	return Session{botID, SessionGroup, groupID}
}

// TaskSession is the session of a task that a bot works on.
func TaskSession(botID, taskID string) Session { return Session{botID, SessionTask, taskID} }

// RoutineSession is the session of a routine that runs beside the chat.
func RoutineSession(botID, routineID string) Session {
	return Session{botID, SessionRoutine, routineID}
}

// SideSession is the session of a side chat.
func SideSession(botID, sideID string) Session { return Session{botID, SessionSide, sideID} }

// FrontSession is front session n (1, 2, …) of a bot's chat.
func FrontSession(botID string, n int) Session {
	return Session{botID, SessionFront, strconv.Itoa(n)}
}

// PromptSession stands for the session that wrote the prompt of a routine.
func PromptSession(routineID string) Session { return Session{"", SessionPrompt, routineID} }

// BeforeFresh stands for the session that a bot's chat had before a fresh one.
func BeforeFresh(botID string) Session { return Session{BotID: botID, Kind: SessionBeforeFresh} }

const (
	promptPrefix      = "routine:"
	beforeFreshPrefix = "before:"
	frontPrefix       = "side:front-"
)

// Suffix is what sets the text of the session apart from that of the chat.
func (s Session) Suffix() string {
	switch s.Kind {
	case SessionGroup:
		return "@" + s.ID
	case SessionTask:
		return "#" + s.ID
	case SessionRoutine:
		return "@routine:" + s.ID
	case SessionSide:
		return "@side:" + s.ID
	case SessionFront:
		return "@" + frontPrefix + s.ID
	}
	return ""
}

// String is the text that the database and the tokens of the bots hold.
func (s Session) String() string {
	switch s.Kind {
	case SessionPrompt:
		return promptPrefix + s.ID
	case SessionBeforeFresh:
		return beforeFreshPrefix + s.BotID
	}
	return s.BotID + s.Suffix()
}

// ParseSession reads what String has written.
func ParseSession(text string) Session {
	if id, ok := strings.CutPrefix(text, promptPrefix); ok {
		return PromptSession(id)
	}
	if botID, ok := strings.CutPrefix(text, beforeFreshPrefix); ok {
		return BeforeFresh(botID)
	}
	if botID, id, ok := strings.Cut(text, "#"); ok {
		return TaskSession(botID, id)
	}
	botID, rest, ok := strings.Cut(text, "@")
	if !ok {
		return ChatSession(botID)
	}
	if n, ok := strings.CutPrefix(rest, frontPrefix); ok {
		return Session{botID, SessionFront, n}
	}
	if id, ok := strings.CutPrefix(rest, "side:"); ok {
		return SideSession(botID, id)
	}
	if id, ok := strings.CutPrefix(rest, "routine:"); ok {
		return RoutineSession(botID, id)
	}
	return GroupSession(botID, rest)
}

// IsZero reports whether no session is named.
func (s Session) IsZero() bool { return s == Session{} }

// GroupID is the group of the session, "" when it is not one of a group.
func (s Session) GroupID() string { return s.idOf(SessionGroup) }

// TaskID is the task of the session, "" when it is not one of a task.
func (s Session) TaskID() string { return s.idOf(SessionTask) }

// RoutineID is the routine that runs in the session beside the chat, else "".
func (s Session) RoutineID() string { return s.idOf(SessionRoutine) }

// SideID is the side chat of the session, else "".
func (s Session) SideID() string { return s.idOf(SessionSide) }

func (s Session) idOf(k SessionKind) string {
	if s.Kind == k {
		return s.ID
	}
	return ""
}
