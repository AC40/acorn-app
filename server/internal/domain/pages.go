package domain

import (
	"time"
)

const (
	PageMarkdown = "markdown"
	PageHTML     = "html"
)

type Page struct {
	ID        string    `json:"id"`
	BotID     string    `json:"botId"`
	Name      string    `json:"name"`
	Title     string    `json:"title"`
	Format    string    `json:"format"`
	Version   int       `json:"version"`
	Excerpt   string    `json:"excerpt"`
	Size      int       `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	UpdatedBy string    `json:"updatedBy"`
	Content   *string   `json:"content,omitempty"`
}

type PageVersion struct {
	PageID       string    `json:"pageId"`
	Version      int       `json:"version"`
	Title        string    `json:"title"`
	Format       string    `json:"format"`
	Size         int       `json:"size"`
	Source       string    `json:"source"`
	RestoredFrom *int      `json:"restoredFrom,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
	Content      *string   `json:"content,omitempty"`
}

type PageCardData struct {
	PageID  string `json:"pageId"`
	Name    string `json:"name"`
	Title   string `json:"title"`
	Format  string `json:"format"`
	Version int    `json:"version"`
	Action  string `json:"action"`
	Excerpt string `json:"excerpt"`
}
