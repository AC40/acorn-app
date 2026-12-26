// Package domain holds the Go types of every object in docs/PROTOCOL.md.
// JSON tags match the protocol exactly. Nullable protocol fields are
// pointers or nil slices without omitempty; lists that are never null are
// normalized with the helpers in this package before they are sent.
package domain

import (
	"time"
)

// ServerInfo describes the server (GET /api/info).
type ServerInfo struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	SetupComplete bool   `json:"setupComplete"`
	Hostname      string `json:"hostname"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	DataDir       string `json:"dataDir"`
	UptimeSeconds int64  `json:"uptimeSeconds"`
	// Can names what came later, so that an app does not offer it on a server
	// that is too old for it.
	Can []string `json:"can"`
	// Nightlies: the apps of this server take nightly versions, too.
	Nightlies bool `json:"nightlies"`
}

// Platforms of a device.
const (
	PlatformMacOS = "macos"
	PlatformIOS   = "ios"
	PlatformCLI   = "cli"
)

// Device is a paired client.
type Device struct {
	ID         string                `json:"id"`
	Name       string                `json:"name"`
	Platform   string                `json:"platform"`
	CreatedAt  time.Time             `json:"createdAt"`
	LastSeenAt time.Time             `json:"lastSeenAt"`
	Online     bool                  `json:"online"`
	Computer   *ComputerCapabilities `json:"computer"`
	// Rights is what the device may do: all, approve or chat.
	Rights Rights `json:"rights"`
}

// ComputerCapabilities is what a client computer offers to bots.
type ComputerCapabilities struct {
	Enabled       bool   `json:"enabled"`
	Screen        bool   `json:"screen"`
	Accessibility bool   `json:"accessibility"`
	Shell         bool   `json:"shell"`
	AppleScript   bool   `json:"appleScript"`
	DisplayName   string `json:"displayName"`
}

// Upload is a stored upload (server side record).
type Upload struct {
	AttachmentRef
	Path      string
	CreatedAt time.Time
}

// FileEntry is one file or folder.
type FileEntry struct {
	Name       string    `json:"name"`
	Path       string    `json:"path"`
	IsDir      bool      `json:"isDir"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modifiedAt"`
	MimeType   string    `json:"mimeType"`
}

// Notification is shown in the inbox.
type Notification struct {
	ID        string    `json:"id"`
	BotID     string    `json:"botId"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	ItemID    *string   `json:"itemId"`
	CreatedAt time.Time `json:"createdAt"`
	Read      bool      `json:"read"`
	// SnoozedUntil hides it from the inbox until then; ReturnedAt is when
	// the last snooze ended.
	SnoozedUntil *time.Time `json:"snoozedUntil,omitempty"`
	ReturnedAt   *time.Time `json:"returnedAt,omitempty"`
}
