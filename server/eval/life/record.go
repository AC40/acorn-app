package life

import (
	"time"

	"acorn/eval/month"
)

type Record struct {
	Set     string `json:"set"`
	Label   string `json:"label"`
	Profile string `json:"profile"`
	Model   string `json:"model"`
	Acorn   string `json:"acorn"`
	Session string `json:"session"`

	Snapshots []Snapshot `json:"snapshots"`
	Answers   []Answer   `json:"answers"`
	Usage     []Use      `json:"usage"`
	Problems  []string   `json:"problems,omitempty"`
}

type Snapshot struct {
	Part   int      `json:"part"`
	Store  string   `json:"store"`
	Items  []string `json:"items"`
	Bytes  int      `json:"bytes,omitempty"`
	Beside bool     `json:"beside,omitempty"`
}

type Answer struct {
	Ask   string   `json:"ask"`
	Text  string   `json:"text"`
	Knew  string   `json:"knew,omitempty"`
	Saw   string   `json:"saw,omitempty"`
	Tools []string `json:"tools,omitempty"`
	Use   Use      `json:"use"`
}

type Use struct {
	Of         string  `json:"of"`
	Turns      int     `json:"turns"`
	Input      int64   `json:"input"`
	Output     int64   `json:"output"`
	CacheRead  int64   `json:"cacheRead"`
	CacheWrite int64   `json:"cacheWrite"`
	Seconds    float64 `json:"seconds"`
}

func (u Use) Tokens() int64 { return u.Input + u.Output + u.CacheRead + u.CacheWrite }

func (r *Record) Save(path string) error { return month.SaveJSON(path, r) }

func LoadRecord(path string) (*Record, error) { return month.LoadJSON[Record](path) }

func days(from, to time.Time) int { return int(to.Sub(from).Hours() / 24) }
