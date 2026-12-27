package domain

import (
	"time"
)

// Kinds of deleted things (Settings › Storage › Recently Deleted).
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

// DeletedThing is something that was deleted and can still come back.
type DeletedThing struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
	// Detail says more, e.g. a bot's handle or the bot a routine belongs to.
	Detail    string    `json:"detail"`
	Avatar    *Avatar   `json:"avatar,omitempty"`
	DeletedAt time.Time `json:"deletedAt"`
	// PurgeAt is when it is gone for good (nil: kept until the user removes it).
	PurgeAt *time.Time `json:"purgeAt"`
}

// RestoreResult is the answer to a restore. Note says what is different
// from before ("" when nothing is).
type RestoreResult struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
	Note string `json:"note"`
}

// BotTrash is what is needed to bring a deleted bot back.
type BotTrash struct {
	// Archive is its folder's name in data/archive.
	Archive string `json:"archive,omitempty"`
	// Groups are the groups it was in, with its place in each.
	Groups []TrashedMembership `json:"groups,omitempty"`
}

// TrashedMembership is the place a deleted bot had in a group.
type TrashedMembership struct {
	GroupID string `json:"groupId"`
	Index   int    `json:"index"`
	// Emptied: it was the last member, so the group was deleted with it.
	Emptied bool `json:"emptied,omitempty"`
}
