package domain

import (
	"time"
)

type ServerInfo struct {
	Name          string   `json:"name"`
	Version       string   `json:"version"`
	SetupComplete bool     `json:"setupComplete"`
	Hostname      string   `json:"hostname"`
	OS            string   `json:"os"`
	Arch          string   `json:"arch"`
	DataDir       string   `json:"dataDir"`
	UptimeSeconds int64    `json:"uptimeSeconds"`
	Can           []string `json:"can"`
	Nightlies     bool     `json:"nightlies"`
}

const (
	PlatformMacOS = "macos"
	PlatformIOS   = "ios"
	PlatformCLI   = "cli"
)

type Device struct {
	ID         string                `json:"id"`
	Name       string                `json:"name"`
	Platform   string                `json:"platform"`
	CreatedAt  time.Time             `json:"createdAt"`
	LastSeenAt time.Time             `json:"lastSeenAt"`
	Online     bool                  `json:"online"`
	Computer   *ComputerCapabilities `json:"computer"`
	Rights     Rights                `json:"rights"`
}

type ComputerCapabilities struct {
	Enabled       bool   `json:"enabled"`
	Screen        bool   `json:"screen"`
	Accessibility bool   `json:"accessibility"`
	Shell         bool   `json:"shell"`
	AppleScript   bool   `json:"appleScript"`
	DisplayName   string `json:"displayName"`
}

type Upload struct {
	AttachmentRef
	Path      string
	CreatedAt time.Time
}

type FileEntry struct {
	Name       string    `json:"name"`
	Path       string    `json:"path"`
	IsDir      bool      `json:"isDir"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modifiedAt"`
	MimeType   string    `json:"mimeType"`
}

type Notification struct {
	ID           string     `json:"id"`
	BotID        string     `json:"botId"`
	Title        string     `json:"title"`
	Body         string     `json:"body"`
	ItemID       *string    `json:"itemId"`
	CreatedAt    time.Time  `json:"createdAt"`
	Read         bool       `json:"read"`
	SnoozedUntil *time.Time `json:"snoozedUntil,omitempty"`
	ReturnedAt   *time.Time `json:"returnedAt,omitempty"`
}
