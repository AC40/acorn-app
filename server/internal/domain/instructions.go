package domain

import "time"

// AuthorUnknown wrote the instructions from before their history was kept.
const AuthorUnknown = "unknown"

// InstructionAuthor is who wrote a version: AuthorUser, AuthorBot or
// AuthorUnknown. For the user, ID and Name are
// the device; for a bot, the bot as it was called then.
type InstructionAuthor struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// InstructionVersion is one version of a bot's instructions.
type InstructionVersion struct {
	Version      int               `json:"version"`
	Text         string            `json:"text"`
	Author       InstructionAuthor `json:"author"`
	RestoredFrom *int              `json:"restoredFrom"`
	CreatedAt    time.Time         `json:"createdAt"`
}
