package domain

import "time"

const (
	ActionRunning = "running"
	ActionDone    = "done"
	ActionFailed  = "failed"
)

type PageAction struct {
	Key       string         `json:"key"`
	Name      string         `json:"name,omitempty"`
	Label     string         `json:"label"`
	Kind      string         `json:"kind"`
	Target    string         `json:"target"`
	Primary   bool           `json:"primary,omitempty"`
	Does      string         `json:"does"`
	Problem   string         `json:"problem,omitempty"`
	Confirmed bool           `json:"confirmed"`
	Run       *PageActionRun `json:"run,omitempty"`
}

type PageActionRun struct {
	ID         string     `json:"id"`
	PageID     string     `json:"pageId"`
	Key        string     `json:"key"`
	Kind       string     `json:"kind"`
	State      string     `json:"state"`
	Detail     string     `json:"detail,omitempty"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`

	Ref string `json:"-"`
}
