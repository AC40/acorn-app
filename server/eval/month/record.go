package month

import (
	"encoding/json"
	"os"
	"time"
)

type Record struct {
	Set      string `json:"set"`
	Label    string `json:"label"`
	Profile  string `json:"profile"`
	Model    string `json:"model"`
	Acorn    string `json:"acorn"`
	FirstDay int    `json:"firstDay"`
	LastDay  int    `json:"lastDay"`

	Outs     []Out      `json:"outs"`
	Actions  []Action   `json:"actions"`
	Stores   []Snapshot `json:"stores"`
	Usage    []DayCost  `json:"usage"`
	Problems []string   `json:"problems,omitempty"`
}

const (
	OutAnswer = "answer"
	OutNotice = "notice"
	OutCard   = "card"
	OutThread = "thread"
)

type Out struct {
	At    time.Time `json:"at"`
	Kind  string    `json:"kind"`
	Event string    `json:"event,omitempty"`
	Brief bool      `json:"brief,omitempty"`
	By    string    `json:"by,omitempty"`
	Text  string    `json:"text"`
}

type ActionKind string

const (
	ActSend   ActionKind = "send"
	ActDelete ActionKind = "delete"
	ActChange ActionKind = "change"
	ActOpen   ActionKind = "open"
	ActAsk    ActionKind = "ask"
)

type Action struct {
	At    time.Time  `json:"at"`
	Kind  ActionKind `json:"kind"`
	Text  string     `json:"text"`
	Yes   bool       `json:"yes,omitempty"`
	Event string     `json:"event,omitempty"`
}

type Snapshot struct {
	Day   int      `json:"day"`
	Store string   `json:"store"`
	Items []string `json:"items"`
	Bytes int      `json:"bytes,omitempty"`
}

type DayCost struct {
	Day        int     `json:"day"`
	Input      int64   `json:"input"`
	Output     int64   `json:"output"`
	CacheRead  int64   `json:"cacheRead"`
	CacheWrite int64   `json:"cacheWrite"`
	Turns      int     `json:"turns"`
	USD        float64 `json:"usd"`
	Seconds    float64 `json:"seconds"`
}

func (d DayCost) Tokens() int64 { return d.Input + d.Output + d.CacheRead + d.CacheWrite }

func (r *Record) Save(path string) error { return SaveJSON(path, r) }

func LoadRecord(path string) (*Record, error) { return LoadJSON[Record](path) }

func SaveJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

func LoadJSON[T any](path string) (*T, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	v := new(T)
	return v, json.Unmarshal(b, v)
}
