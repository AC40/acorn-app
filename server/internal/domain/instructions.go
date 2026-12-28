package domain

import "time"

type InstructionAuthor struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

type InstructionVersion struct {
	Version      int               `json:"version"`
	Text         string            `json:"text"`
	Author       InstructionAuthor `json:"author"`
	RestoredFrom *int              `json:"restoredFrom"`
	CreatedAt    time.Time         `json:"createdAt"`
}
