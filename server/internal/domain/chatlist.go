package domain

import "time"

// ChatList is how the user arranged the list of bots and groups. It is kept
// on the server so that every device shows the same list. A chat is a bot
// or a group, named by its id.
type ChatList struct {
	// Pins are the pinned chats, top first.
	Pins     []string      `json:"pins"`
	Sections []ChatSection `json:"sections"`
	// Chats has an entry only for chats that differ from the default.
	Chats map[string]ChatPlace `json:"chats"`
}

// ChatSection is a named, foldable part of the list.
type ChatSection struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Folded bool   `json:"folded"`
}

// ChatPlace is the list state of one chat.
type ChatPlace struct {
	SectionID string `json:"sectionId,omitempty"`
	Hidden    bool   `json:"hidden,omitempty"`
	Muted     bool   `json:"muted,omitempty"`
	// SnoozedUntil keeps the chat quiet and out of the way until then
	// (approvals still show). ReturnedAt is when the last snooze ended: the
	// chat is listed as if it had news at that time.
	SnoozedUntil *time.Time `json:"snoozedUntil,omitempty"`
	ReturnedAt   *time.Time `json:"returnedAt,omitempty"`
}

// ChatPlaceInput changes the list state of one chat; missing fields stay.
type ChatPlaceInput struct {
	Pinned       *bool               `json:"pinned"`
	SectionID    Optional[string]    `json:"sectionId"`
	Hidden       *bool               `json:"hidden"`
	Muted        *bool               `json:"muted"`
	SnoozedUntil Optional[time.Time] `json:"snoozedUntil"`
}

// ChatSectionInput makes or changes a section; missing fields stay.
type ChatSectionInput struct {
	Name   *string `json:"name"`
	Folded *bool   `json:"folded"`
	// Index moves the section to this place (0 = first).
	Index *int `json:"index"`
	// ChatIDs puts these chats into a new section.
	ChatIDs []string `json:"chatIds"`
}

// Kinds of deleted things (Settings › Deleted).
const (
	DeletedBot          = "bot"
	DeletedGroup        = "group"
	DeletedRoutine      = "routine"
	DeletedMemory       = "memory"
	DeletedRule         = "rule"
	DeletedNotification = "notification"
	DeletedSecret       = "secret"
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
