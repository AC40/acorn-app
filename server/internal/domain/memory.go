package domain

import (
	"encoding/json"
	"strings"
	"time"
)

type MemoryKind string

const (
	MemoryCore    MemoryKind = "core"
	MemoryFact    MemoryKind = "fact"
	MemoryEpisode MemoryKind = "episode"
)

type MemorySource string

const (
	SourceBot      MemorySource = "bot"
	SourceOutside  MemorySource = "outside"
	SourceUser     MemorySource = "user"
	SourceImported MemorySource = "imported"
)

type Memory struct {
	ID        string       `json:"id"`
	BotID     *string      `json:"botId"`
	Kind      MemoryKind   `json:"kind"`
	Content   string       `json:"content"`
	Pinned    bool         `json:"pinned"`
	Source    MemorySource `json:"source"`
	SaidBy    string       `json:"saidBy,omitempty"`
	Over      string       `json:"over,omitempty"`
	Past      Past         `json:"past,omitempty"`
	CreatedAt time.Time    `json:"createdAt"`
	UpdatedAt time.Time    `json:"updatedAt"`
}

type Past []PastValue

type PastValue struct {
	Until  string
	SaidBy string
	Text   string
}

func (v PastValue) String() string {
	switch {
	case v.Until == "":
		return v.Text
	case v.SaidBy != "":
		return "until " + v.Until + " (says " + v.SaidBy + "): " + v.Text
	}
	return "until " + v.Until + ": " + v.Text
}

func (p Past) MarshalJSON() ([]byte, error) {
	lines := make([]string, len(p))
	for i, v := range p {
		lines[i] = v.String()
	}
	return json.Marshal(strings.Join(lines, "\n"))
}

func (p *Past) UnmarshalJSON(raw []byte) error {
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return err
	}
	for line := range strings.Lines(text) {
		*p = append(*p, PastValue{Text: strings.TrimSuffix(line, "\n")})
	}
	return nil
}
