package life

import (
	"encoding/json"
	"os"
	"time"
)

// Record is what an assistant said and kept in one life. The scorer sees
// only this and the script, so a life can be scored again without a model.
type Record struct {
	Set     string `json:"set"`
	Label   string `json:"label"`
	Profile string `json:"profile"`
	Model   string `json:"model"`
	Acorn   string `json:"acorn"`
	// Session says how the questions were asked: "goes on" (the session of
	// the chat, compacted at the end of each part) or "fresh".
	Session string `json:"session"`

	Snapshots []Snapshot `json:"snapshots"`
	Answers   []Answer   `json:"answers"`
	Usage     []Use      `json:"usage"`
	Problems  []string   `json:"problems,omitempty"`
}

// Snapshot is what a store holds at the end of a part.
type Snapshot struct {
	Part  int      `json:"part"`
	Store string   `json:"store"` // memories, files, …
	Items []string `json:"items"`
	// Beside: the bot does not keep facts there on purpose, and the user
	// does not see it as memory (the chat itself, a bin, a transcript). It
	// counts only for "asked to forget", and only as a remark.
	Beside bool `json:"beside,omitempty"`
}

// Answer is what the assistant said to a question.
type Answer struct {
	Ask  string `json:"ask"`
	Text string `json:"text"`
	// Knew is what it had in mind before the question: prompt, summary, the
	// messages since. Saw is what its tools gave it for this answer.
	Knew  string   `json:"knew,omitempty"`
	Saw   string   `json:"saw,omitempty"`
	Tools []string `json:"tools,omitempty"` // with their arguments, in order
	Use   Use      `json:"use"`
}

// Use is what something took.
type Use struct {
	Of         string  `json:"of"` // part 3, questions 4
	Turns      int     `json:"turns"`
	Input      int64   `json:"input"`
	Output     int64   `json:"output"`
	CacheRead  int64   `json:"cacheRead"`
	CacheWrite int64   `json:"cacheWrite"`
	Seconds    float64 `json:"seconds"`
}

// Tokens is the sum of all kinds.
func (u Use) Tokens() int64 { return u.Input + u.Output + u.CacheRead + u.CacheWrite }

// Save writes the record.
func (r *Record) Save(path string) error {
	b, err := json.MarshalIndent(r, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// LoadRecord reads a record.
func LoadRecord(path string) (*Record, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	r := &Record{}
	return r, json.Unmarshal(b, r)
}

func days(from, to time.Time) int { return int(to.Sub(from).Hours() / 24) }
