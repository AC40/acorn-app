package domain

import (
	"time"
)

// Page formats.
const (
	PageMarkdown = "markdown"
	PageHTML     = "html"
)

// Page is a document a bot keeps up to date.
type Page struct {
	ID      string `json:"id"`
	BotID   string `json:"botId"`
	Name    string `json:"name"`
	Title   string `json:"title"`
	Format  string `json:"format"`
	Version int    `json:"version"`
	// Excerpt is the start of the page as plain text (for cards and lists).
	Excerpt   string    `json:"excerpt"`
	Size      int       `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// UpdatedBy is "bot" or "user" (a restore).
	UpdatedBy string  `json:"updatedBy"`
	Content   *string `json:"content,omitempty"`
}

// PageVersion is one kept version of a page.
type PageVersion struct {
	PageID  string `json:"pageId"`
	Version int    `json:"version"`
	Title   string `json:"title"`
	Format  string `json:"format"`
	Size    int    `json:"size"`
	// Source is "write", "update" or "restore".
	Source       string    `json:"source"`
	RestoredFrom *int      `json:"restoredFrom,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
	Content      *string   `json:"content,omitempty"`
}

// PageCardData is the data of a page item.
type PageCardData struct {
	PageID  string `json:"pageId"`
	Name    string `json:"name"`
	Title   string `json:"title"`
	Format  string `json:"format"`
	Version int    `json:"version"`
	// Action is "created" or "updated".
	Action  string `json:"action"`
	Excerpt string `json:"excerpt"`
}
