package domain

import (
	"encoding/json"
	"strings"
	"time"
)

// MemoryKind says what sort of memory it is.
type MemoryKind string

const (
	MemoryCore    MemoryKind = "core"
	MemoryFact    MemoryKind = "fact"
	MemoryEpisode MemoryKind = "episode"
)

// MemorySource says where a memory came from.
type MemorySource string

const (
	SourceBot MemorySource = "bot"
	// SourceOutside: other people said it, in a mail or on a page. See
	// Memory.SaidBy.
	SourceOutside MemorySource = "outside"
	SourceUser    MemorySource = "user"
	// SourceImported: from another assistant; the user checked it.
	SourceImported MemorySource = "imported"
)

// Memory is one remembered thing.
type Memory struct {
	ID      string       `json:"id"`
	BotID   *string      `json:"botId"`
	Kind    MemoryKind   `json:"kind"`
	Content string       `json:"content"`
	Pinned  bool         `json:"pinned"`
	Source  MemorySource `json:"source"`
	// SaidBy names who said it when Source is "outside".
	SaidBy string `json:"saidBy,omitempty"`
	// Over is the memory that this newer report of others is about. It
	// stands next to it and does not replace it.
	Over string `json:"over,omitempty"`
	// Past holds the earlier values, the newest first.
	Past      Past      `json:"past,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Past is what a memory said before. The apps get it as text.
type Past []PastValue

// PastValue is one earlier value of a memory.
type PastValue struct {
	Until string // the day until which it held, "3 Mar 2027"
	// SaidBy names who said it, when it was a report of others.
	SaidBy string
	Text   string
}

// String is one line for people: "until 3 Mar 2027: …".
func (v PastValue) String() string {
	switch {
	case v.Until == "":
		return v.Text
	case v.SaidBy != "":
		return "until " + v.Until + " (says " + v.SaidBy + "): " + v.Text
	}
	return "until " + v.Until + ": " + v.Text
}

// MarshalJSON writes the values as text, one on a line.
func (p Past) MarshalJSON() ([]byte, error) {
	lines := make([]string, len(p))
	for i, v := range p {
		lines[i] = v.String()
	}
	return json.Marshal(strings.Join(lines, "\n"))
}

// UnmarshalJSON is for clients. A line stays a text: the server never reads out
// of it who said something.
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
