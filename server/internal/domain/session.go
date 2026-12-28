package domain

import (
	"strconv"
	"strings"
)

type Session struct {
	BotID string
	Kind  SessionKind
	ID    string
}

type SessionKind int

const (
	SessionChat SessionKind = iota
	SessionGroup
	SessionTask
	SessionRoutine
	SessionSide
	SessionFront

	SessionPrompt
	SessionBeforeFresh
)

func ChatSession(botID string) Session { return Session{BotID: botID} }

func GroupSession(botID, groupID string) Session {
	if groupID == "" {
		return ChatSession(botID)
	}
	return Session{botID, SessionGroup, groupID}
}

func TaskSession(botID, taskID string) Session { return Session{botID, SessionTask, taskID} }

func RoutineSession(botID, routineID string) Session {
	return Session{botID, SessionRoutine, routineID}
}

func SideSession(botID, sideID string) Session { return Session{botID, SessionSide, sideID} }

func FrontSession(botID string, n int) Session {
	return Session{botID, SessionFront, strconv.Itoa(n)}
}

func PromptSession(routineID string) Session { return Session{"", SessionPrompt, routineID} }

func BeforeFresh(botID string) Session { return Session{BotID: botID, Kind: SessionBeforeFresh} }

const (
	SessionMark     = "@"
	SessionTaskMark = "#"

	promptPrefix      = "routine:"
	beforeFreshPrefix = "before:"
	frontPrefix       = "side:front-"
)

func (s Session) Suffix() string {
	switch s.Kind {
	case SessionGroup:
		return SessionMark + s.ID
	case SessionTask:
		return SessionTaskMark + s.ID
	case SessionRoutine:
		return SessionMark + "routine:" + s.ID
	case SessionSide:
		return SessionMark + "side:" + s.ID
	case SessionFront:
		return SessionMark + frontPrefix + s.ID
	}
	return ""
}

func (s Session) String() string {
	switch s.Kind {
	case SessionPrompt:
		return promptPrefix + s.ID
	case SessionBeforeFresh:
		return beforeFreshPrefix + s.BotID
	}
	return s.BotID + s.Suffix()
}

func ParseSession(text string) Session {
	if id, ok := strings.CutPrefix(text, promptPrefix); ok {
		return PromptSession(id)
	}
	if botID, ok := strings.CutPrefix(text, beforeFreshPrefix); ok {
		return BeforeFresh(botID)
	}
	if botID, id, ok := strings.Cut(text, SessionTaskMark); ok {
		return TaskSession(botID, id)
	}
	botID, rest, ok := strings.Cut(text, SessionMark)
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

func (s Session) IsZero() bool { return s == Session{} }

func (s Session) GroupID() string { return s.idOf(SessionGroup) }

func (s Session) TaskID() string { return s.idOf(SessionTask) }

func (s Session) RoutineID() string { return s.idOf(SessionRoutine) }

func (s Session) SideID() string { return s.idOf(SessionSide) }

func (s Session) idOf(k SessionKind) string {
	if s.Kind == k {
		return s.ID
	}
	return ""
}
