package domain

import (
	"encoding/json"
	"strings"
	"time"
)

// Column types of a page's data collection.
const (
	ColText     = "text"
	ColNumber   = "number"
	ColDate     = "date"
	ColChoice   = "choice"
	ColCheckbox = "checkbox"
	ColPerson   = "person"
	ColLink     = "link"
)

// ColumnTypes lists the column types.
var ColumnTypes = []string{ColText, ColNumber, ColDate, ColChoice, ColCheckbox, ColPerson, ColLink}

// Collection is a table of data that belongs to a page (a tracker).
type Collection struct {
	ID     string `json:"id"`
	PageID string `json:"pageId"`
	BotID  string `json:"botId"`
	// Name is what blocks and tools call it, unique on its page.
	Name    string   `json:"name"`
	Title   string   `json:"title"`
	Columns []Column `json:"columns"`
	// Rev goes up by one with every change of rows or columns.
	Rev       int64     `json:"rev"`
	RowCount  int       `json:"rowCount"`
	Deleted   bool      `json:"deleted,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Column is one typed column. Cells are stored under its id, so a rename
// touches no row; a deleted column keeps its cells and can come back.
type Column struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Type    string         `json:"type"`
	Unit    string         `json:"unit,omitempty"` // shown after a number: "€", "kg"
	Options []ColumnOption `json:"options,omitempty"`
	Deleted bool           `json:"deleted,omitempty"`
	// Was holds earlier names, so blocks that use one keep working.
	Was []string `json:"was,omitempty"`
}

// ColumnOption is one choice. Cells hold its id. A deleted option still
// shows where it is used.
type ColumnOption struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Color   string `json:"color"`
	Deleted bool   `json:"deleted,omitempty"`
}

// CollectionRow is one row. Cells maps column id to value: string for text,
// date ("2026-12-22" or "2026-12-22T15:30", the user's clock), choice (option
// id), person and link; number; true for a ticked checkbox. An empty cell is
// left out.
type CollectionRow struct {
	ID string `json:"id"`
	// Version goes up with every change of the row; send it back with an
	// edit so that a newer change of the same cell is not lost.
	Version   int            `json:"version"`
	Cells     map[string]any `json:"cells"`
	Position  float64        `json:"position"`
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
	UpdatedBy Author         `json:"updatedBy"`

	// CellVersions is the row version at which each cell last changed.
	CellVersions map[string]int `json:"-"`
	Deleted      bool           `json:"-"`
}

// Kinds of change to a collection.
const (
	ChangeCreate  = "create"
	ChangeAdd     = "add"
	ChangeUpdate  = "update"
	ChangeDelete  = "delete"
	ChangeColumns = "columns"
	ChangeDrop    = "drop" // the collection itself was deleted
	ChangeUndo    = "undo"
)

// CollectionChange is one entry of a collection's history. The user, the
// bot, or a script of the page (Via "page", in the user's name) made it.
type CollectionChange struct {
	ID           string `json:"id"`
	CollectionID string `json:"collectionId"`
	Rev          int64  `json:"rev"`
	Kind         string `json:"kind"`
	Author       Author `json:"author"`
	Via          string `json:"via,omitempty"`
	// Summary is one line for people: `Changed Stage of “ACME” to Won`.
	Summary   string         `json:"summary"`
	Rows      int            `json:"rows"`
	Details   []ChangeDetail `json:"details,omitempty"`
	CreatedAt time.Time      `json:"createdAt"`
	UndoOf    *string        `json:"undoOf,omitempty"`
	UndoneBy  *string        `json:"undoneBy,omitempty"`

	Ops []ChangeOp `json:"-"`
}

// ChangeDetail is one changed cell, as text.
type ChangeDetail struct {
	RowID  string `json:"rowId"`
	Row    string `json:"row"`
	Column string `json:"column"`
	From   string `json:"from"`
	To     string `json:"to"`
}

// OpKind is what one ChangeOp did. The history of a table stores these words.
type OpKind string

const (
	OpAdd     OpKind = "add"
	OpCells   OpKind = "cells"
	OpDelete  OpKind = "delete"
	OpRestore OpKind = "restore" // a deleted row
	OpColumns OpKind = "columns"
	OpDrop    OpKind = "drop" // the table itself
	OpUndrop  OpKind = "undrop"
)

// ChangeOp is what one change did, with what is needed to take it back.
type ChangeOp struct {
	Op  OpKind `json:"op"`
	Row string `json:"row,omitempty"`
	// Before and After hold only the changed cells; null is an empty cell.
	Before map[string]any `json:"before,omitempty"`
	After  map[string]any `json:"after,omitempty"`
	// A moved row.
	PosBefore *float64 `json:"posBefore,omitempty"`
	PosAfter  *float64 `json:"posAfter,omitempty"`

	ColumnsBefore []Column `json:"columnsBefore,omitempty"`
	ColumnsAfter  []Column `json:"columnsAfter,omitempty"`
	TitleBefore   string   `json:"titleBefore,omitempty"`
	TitleAfter    string   `json:"titleAfter,omitempty"`
}

// PageDataEvent is the data of a page.data event.
type PageDataEvent struct {
	PageID     string            `json:"pageId"`
	BotID      string            `json:"botId"`
	Collection Collection        `json:"collection"` // with its new rev
	Change     *CollectionChange `json:"change,omitempty"`
	// Rows holds the changed rows as they are now, Removed the ids of rows
	// that are gone. Reload: too many to list, read the collection again.
	Rows    []CollectionRow `json:"rows,omitempty"`
	Removed []string        `json:"removed,omitempty"`
	Reload  bool            `json:"reload,omitempty"`
}

// States of a page button's run.
const (
	ActionRunning = "running"
	ActionDone    = "done"
	ActionFailed  = "failed"
)

// PageAction is a button of a page, read from the page's content.
type PageAction struct {
	// Key names this button and what it does; when either changes, the key
	// changes and the user is asked again.
	Key string `json:"key"`
	// Name is how a script of an HTML page calls it.
	Name    string `json:"name,omitempty"`
	Label   string `json:"label"`
	Kind    string `json:"kind"` // routine | message | ...
	Target  string `json:"target"`
	Primary bool   `json:"primary,omitempty"`
	// Does says what a press does, for the question before the first run.
	Does string `json:"does"`
	// Problem says why the button cannot run ("" = it can).
	Problem   string         `json:"problem,omitempty"`
	Confirmed bool           `json:"confirmed"`
	Run       *PageActionRun `json:"run,omitempty"`
}

// PageActionRun is one press of a page button.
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

// OptionInput is a choice given as a plain name or as {name, color}.
type OptionInput struct {
	Name  string `json:"name"`
	Color string `json:"color,omitempty"`
}

// UnmarshalJSON accepts "Open" and {"name": "Open", "color": "green"}.
func (o *OptionInput) UnmarshalJSON(b []byte) error {
	if strings.HasPrefix(strings.TrimSpace(string(b)), `"`) {
		return json.Unmarshal(b, &o.Name)
	}
	type plain OptionInput
	return json.Unmarshal(b, (*plain)(o))
}
