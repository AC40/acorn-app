package domain

import "time"

type MemoryFile struct {
	ID        string
	BotID     *string
	Path      string
	Content   string
	CreatedAt time.Time
	UpdatedAt time.Time
}
