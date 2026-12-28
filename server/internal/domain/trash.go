package domain

import (
	"time"
)

const (
	DeletedBot          = "bot"
	DeletedGroup        = "group"
	DeletedRoutine      = "routine"
	DeletedMemory       = "memory"
	DeletedRule         = "rule"
	DeletedNotification = "notification"
	DeletedSecret       = "secret"
	DeletedMeeting      = "meeting"
)

type DeletedThing struct {
	Kind      string     `json:"kind"`
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Detail    string     `json:"detail"`
	Avatar    *Avatar    `json:"avatar,omitempty"`
	DeletedAt time.Time  `json:"deletedAt"`
	PurgeAt   *time.Time `json:"purgeAt"`
}

type RestoreResult struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
	Note string `json:"note"`
}

type BotTrash struct {
	Archive string              `json:"archive,omitempty"`
	Groups  []TrashedMembership `json:"groups,omitempty"`
}

type TrashedMembership struct {
	GroupID string `json:"groupId"`
	Index   int    `json:"index"`
	Emptied bool   `json:"emptied,omitempty"`
}
