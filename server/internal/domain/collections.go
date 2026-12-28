package domain

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	ColText     = "text"
	ColNumber   = "number"
	ColDate     = "date"
	ColChoice   = "choice"
	ColCheckbox = "checkbox"
	ColPerson   = "person"
	ColLink     = "link"
)

var ColumnTypes = []string{ColText, ColNumber, ColDate, ColChoice, ColCheckbox, ColPerson, ColLink}

type Collection struct {
	ID        string    `json:"id"`
	PageID    string    `json:"pageId"`
	BotID     string    `json:"botId"`
	Name      string    `json:"name"`
	Title     string    `json:"title"`
	Columns   []Column  `json:"columns"`
	Rev       int64     `json:"rev"`
	RowCount  int       `json:"rowCount"`
	Deleted   bool      `json:"deleted,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type Column struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Type    string         `json:"type"`
	Unit    string         `json:"unit,omitempty"`
	Options []ColumnOption `json:"options,omitempty"`
	Deleted bool           `json:"deleted,omitempty"`
	Was     []string       `json:"was,omitempty"`
}

type ColumnOption struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Color   string `json:"color"`
	Deleted bool   `json:"deleted,omitempty"`
}

type CollectionRow struct {
	ID        string         `json:"id"`
	Version   int            `json:"version"`
	Cells     map[string]any `json:"cells"`
	Position  float64        `json:"position"`
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
	UpdatedBy Author         `json:"updatedBy"`

	CellVersions map[string]int `json:"-"`
	Deleted      bool           `json:"-"`
}

const (
	ChangeCreate  = "create"
	ChangeAdd     = "add"
	ChangeUpdate  = "update"
	ChangeDelete  = "delete"
	ChangeColumns = "columns"
	ChangeDrop    = "drop"
	ChangeUndo    = "undo"
)

type CollectionChange struct {
	ID           string         `json:"id"`
	CollectionID string         `json:"collectionId"`
	Rev          int64          `json:"rev"`
	Kind         string         `json:"kind"`
	Author       Author         `json:"author"`
	Via          string         `json:"via,omitempty"`
	Summary      string         `json:"summary"`
	Rows         int            `json:"rows"`
	Details      []ChangeDetail `json:"details,omitempty"`
	CreatedAt    time.Time      `json:"createdAt"`
	UndoOf       *string        `json:"undoOf,omitempty"`
	UndoneBy     *string        `json:"undoneBy,omitempty"`

	Ops []ChangeOp `json:"-"`
}

type ChangeDetail struct {
	RowID  string `json:"rowId"`
	Row    string `json:"row"`
	Column string `json:"column"`
	From   string `json:"from"`
	To     string `json:"to"`
}

type OpKind string

const (
	OpAdd     OpKind = "add"
	OpCells   OpKind = "cells"
	OpDelete  OpKind = "delete"
	OpRestore OpKind = "restore"
	OpColumns OpKind = "columns"
	OpDrop    OpKind = "drop"
	OpUndrop  OpKind = "undrop"
)

type ChangeOp struct {
	Op        OpKind         `json:"op"`
	Row       string         `json:"row,omitempty"`
	Before    map[string]any `json:"before,omitempty"`
	After     map[string]any `json:"after,omitempty"`
	PosBefore *float64       `json:"posBefore,omitempty"`
	PosAfter  *float64       `json:"posAfter,omitempty"`

	ColumnsBefore []Column `json:"columnsBefore,omitempty"`
	ColumnsAfter  []Column `json:"columnsAfter,omitempty"`
	TitleBefore   string   `json:"titleBefore,omitempty"`
	TitleAfter    string   `json:"titleAfter,omitempty"`
}

type PageDataEvent struct {
	PageID     string            `json:"pageId"`
	BotID      string            `json:"botId"`
	Collection Collection        `json:"collection"`
	Change     *CollectionChange `json:"change,omitempty"`
	Rows       []CollectionRow   `json:"rows,omitempty"`
	Removed    []string          `json:"removed,omitempty"`
	Reload     bool              `json:"reload,omitempty"`
}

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

type OptionInput struct {
	Name  string `json:"name"`
	Color string `json:"color,omitempty"`
}

func (o *OptionInput) UnmarshalJSON(b []byte) error {
	if strings.HasPrefix(strings.TrimSpace(string(b)), `"`) {
		return json.Unmarshal(b, &o.Name)
	}
	type plain OptionInput
	return json.Unmarshal(b, (*plain)(o))
}
