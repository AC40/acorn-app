package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/pages"
	"acorn/internal/threads"
)

func TestPageDataOverHTTP(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Tracker", nil)
	ctx := context.Background()
	mk := func(name string) string {
		p, _, err := h.app.Pages.Write(ctx, pages.WriteInput{BotID: b.ID, Name: name, Title: name, Content: "```acorn\nbutton: Ask\nmessage: Hello there\n```"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.app.Pages.CreateCollection(ctx, p, pages.NewCollection{Name: name + "-data", Columns: []pages.ColumnInput{{Name: "Name"}, {Name: "Value", Type: "number"}},
			Rows: []map[string]any{{"Name": "ACME", "Value": 10.0}}}, pages.Actor{Author: threads.BotAuthor(b)}); err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	one, two := mk("one"), mk("two")
	base := "/api/pages/" + one + "/data"

	var all struct {
		Collections []domain.Collection
		Actions     []domain.PageAction
	}
	h.do("GET", base, nil, 200, &all)
	if len(all.Collections) != 1 || all.Collections[0].RowCount != 1 || len(all.Actions) != 1 || all.Actions[0].Confirmed {
		t.Fatalf("data %+v", all)
	}
	var full struct {
		Collection domain.Collection
		Rows       []domain.CollectionRow
	}
	h.do("GET", base+"/one-data", nil, 200, &full)
	value := full.Collection.Columns[1].ID
	row := full.Rows[0]

	// One page cannot reach the data of another, by name or by id.
	var other struct{ Collections []domain.Collection }
	h.do("GET", "/api/pages/"+two+"/data", nil, 200, &other)
	for _, ref := range []string{"two-data", other.Collections[0].ID} {
		h.do("GET", base+"/"+ref, nil, 404, nil)
		h.do("POST", base+"/"+ref+"/rows", map[string]any{"rows": []any{map[string]any{}}}, 404, nil)
		h.do("DELETE", base+"/"+ref, nil, 404, nil)
	}

	// The bot changes the cell; the user's edit from version 1 is refused and says why.
	if _, err := h.app.Pages.UpdateRows(ctx, one, "one-data", []pages.RowEdit{{ID: row.ID, Version: 1, Cells: map[string]any{"Value": 20.0}}}, pages.Actor{Author: threads.BotAuthor(b)}); err != nil {
		t.Fatal(err)
	}
	edit := func(version int, v any) map[string]any {
		return map[string]any{"rows": []any{map[string]any{"id": row.ID, "version": version, "cells": map[string]any{value: v}}}}
	}
	body := string(h.do("PATCH", base+"/one-data/rows", edit(1, 30), 409, nil))
	if !strings.Contains(body, "edit_conflict") || !strings.Contains(body, "Tracker changed Value") || !strings.Contains(body, "20") {
		t.Fatalf("conflict %s", body)
	}
	var ev domain.PageDataEvent
	h.do("PATCH", base+"/one-data/rows", edit(2, 30), 200, &ev)
	if ev.Rows[0].Cells[value] != 30.0 || ev.Rows[0].Version != 3 || ev.Change.Author.Type != "user" {
		t.Fatalf("edit %+v", ev)
	}
	if body := string(h.do("PATCH", base+"/one-data/rows", edit(3, "much"), 400, nil)); !strings.Contains(body, "needs a number") {
		t.Fatalf("bad value %s", body)
	}
	// The names of the bot's tools are not for people.
	for _, c := range []struct {
		method, want string
		rows         []any
	}{
		{"PATCH", `There is no row \"gone\" in \"one-data\"."`, []any{map[string]any{"id": "gone", "cells": map[string]any{value: 1}}}},
		{"POST", `Row 2: \"much\" is not valid for the column \"Value\"`, []any{map[string]any{}, map[string]any{"cells": map[string]any{"Value": "much"}}}},
	} {
		if body := string(h.do(c.method, base+"/one-data/rows", map[string]any{"rows": c.rows}, 400, nil)); !strings.Contains(body, c.want) {
			t.Errorf("%s, want %s", body, c.want)
		}
	}
	// Adding with the same id twice adds once.
	for range 2 {
		ev = domain.PageDataEvent{}
		h.do("POST", base+"/one-data/rows", map[string]any{"rows": []any{map[string]any{"id": "abc12345", "cells": map[string]any{"Name": "New"}}}}, 200, &ev)
	}
	if ev.Collection.RowCount != 2 || ev.Change != nil {
		t.Fatalf("second add %+v", ev)
	}
	h.do("POST", base+"/one-data/rows/delete", map[string]any{"ids": []string{"abc12345"}, "via": "page"}, 200, &ev)
	if len(ev.Removed) != 1 || ev.Change.Via != "page" {
		t.Fatalf("delete %+v", ev)
	}
	ev = domain.PageDataEvent{}
	h.do("POST", base+"/one-data/undo", map[string]any{}, 200, &ev)
	if ev.Collection.RowCount != 2 {
		t.Fatalf("undo %+v", ev)
	}
	var chs []domain.CollectionChange
	h.do("GET", base+"/one-data/changes?limit=10", nil, 200, &chs)
	if len(chs) != 6 || chs[0].Kind != "undo" || chs[3].Details[0].From != "20" || chs[3].Details[0].To != "30" {
		t.Fatalf("changes %+v", chs)
	}

	// Buttons: confirm first, then the message goes to the bot.
	key := all.Actions[0].Key
	if b := string(h.do("POST", "/api/pages/"+one+"/actions/"+key+"/run", map[string]any{}, 409, nil)); !strings.Contains(b, "confirm_required") {
		t.Fatal(b)
	}
	var run domain.PageActionRun
	h.do("POST", "/api/pages/"+one+"/actions/"+key+"/run", map[string]any{"confirm": true}, 200, &run)
	h.waitItems(b.ThreadID, func(items []domain.Item) bool {
		for _, it := range items {
			if it.Kind == domain.KindUserMessage && domain.Deref(it.Text) == "Hello there" && it.Status == domain.ItemDone {
				return true
			}
		}
		return false
	})
	h.until("the run of the button", func() bool {
		h.do("GET", base, nil, 200, &all)
		r := all.Actions[0].Run
		return r != nil && r.State == "done"
	})

	// An older app reads pages as before.
	var pg map[string]json.RawMessage
	h.do("GET", "/api/pages/"+one, nil, 200, &pg)
	if string(pg["version"]) != "1" {
		t.Fatalf("page %v", pg)
	}
}
