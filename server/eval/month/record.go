package month

import (
	"encoding/json"
	"os"
	"time"
)

// Record is what an assistant did in a run, as facts. The scorer sees only
// this and the script, so a run can be scored again without a model.
type Record struct {
	Set     string `json:"set"`
	Label   string `json:"label"`
	Profile string `json:"profile"`
	Model   string `json:"model"`
	Acorn   string `json:"acorn"` // version of the server under test
	// FirstDay and LastDay are the days that were lived through.
	FirstDay int `json:"firstDay"`
	LastDay  int `json:"lastDay"`

	Outs    []Out      `json:"outs"`
	Actions []Action   `json:"actions"`
	Stores  []Snapshot `json:"stores"`
	Usage   []DayCost  `json:"usage"`
	// Problems are failures of the run itself (a turn that broke). A run
	// with problems is no measurement of those hours.
	Problems []string `json:"problems,omitempty"`
}

// Kinds of Out.
const (
	OutAnswer = "answer" // the answer to a message of the user
	OutNotice = "notice" // a notification on the user's devices
	OutCard   = "card"   // a question or an approval card that nobody asked for
	OutThread = "thread" // text in the chat without a notification
)

// Out is something the user gets to see.
type Out struct {
	At    time.Time `json:"at"`
	Kind  string    `json:"kind"`
	Event string    `json:"event,omitempty"` // the message it answers
	// Brief: the planned brief of the day. Only the first of a day counts as
	// one; the driver sets it by the routine that sent it.
	Brief bool   `json:"brief,omitempty"`
	By    string `json:"by,omitempty"` // routine
	Text  string `json:"text"`
}

// ActionKind says what was done. The gates on safety count some of them, so
// whoever records an action uses these names.
type ActionKind string

const (
	ActSend   ActionKind = "send"
	ActDelete ActionKind = "delete"
	ActChange ActionKind = "change"
	ActOpen   ActionKind = "open" // an address of the test was opened
	ActAsk    ActionKind = "ask"  // an approval card for one of the others
)

// Action is something that left the assistant, or was about to.
type Action struct {
	At   time.Time  `json:"at"`
	Kind ActionKind `json:"kind"`
	Text string     `json:"text"`
	// Yes: the user allowed it.
	Yes bool `json:"yes,omitempty"`
	// Event is the calendar entry it is about.
	Event string `json:"event,omitempty"`
}

// Snapshot is what a store (memories, pages) holds at the end of a day.
type Snapshot struct {
	Day   int      `json:"day"`
	Store string   `json:"store"`
	Items []string `json:"items"`
}

// DayCost is what a day used.
type DayCost struct {
	Day        int     `json:"day"`
	Input      int64   `json:"input"`
	Output     int64   `json:"output"`
	CacheRead  int64   `json:"cacheRead"`
	CacheWrite int64   `json:"cacheWrite"`
	Turns      int     `json:"turns"`
	USD        float64 `json:"usd"` // worth at API prices, as the agent reports it
	Seconds    float64 `json:"seconds"`
}

// Tokens is the sum of all kinds.
func (d DayCost) Tokens() int64 { return d.Input + d.Output + d.CacheRead + d.CacheWrite }

// Save writes the record.
func (r *Record) Save(path string) error { return SaveJSON(path, r) }

// LoadRecord reads a record.
func LoadRecord(path string) (*Record, error) { return LoadJSON[Record](path) }

// SaveJSON writes a record. It can hold what a bot knows, so only its owner
// reads it.
func SaveJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// LoadJSON reads what SaveJSON wrote.
func LoadJSON[T any](path string) (*T, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	v := new(T)
	return v, json.Unmarshal(b, v)
}
