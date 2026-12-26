package pages_test

import (
	"strings"
	"testing"
	"time"

	"acorn/internal/pages"
)

func TestQueries(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	p, _ := deals(t, a, ctx, b)
	day := func(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format("2006-01-02") }
	if _, err := a.Pages.AddRows(ctx, p.ID, "deals", []pages.AddRow{{Cells: map[string]any{"Name": "Soon", "Due": day(3)}}, {Cells: map[string]any{"Name": "Later", "Due": day(30)}},
		{Cells: map[string]any{"Name": "İİİ"}}, {Cells: map[string]any{"Name": "Kaş İzmir"}}}, user); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		q    pages.Query
		want string
	}{
		{pages.Query{Where: []string{"stage is OPEN"}}, "ACME Initech"},
		{pages.Query{Where: []string{"Stage is Open | Won"}, Sort: "Name desc"}, "Initech Globex ACME"},
		{pages.Query{Where: []string{"Stage is not Open", "Name contains ob"}}, "Globex"},
		{pages.Query{Where: []string{"Value >= 300", "Value<1200"}}, "Globex"},
		{pages.Query{Where: []string{"Signed is not checked", "Stage is not empty"}}, "ACME Initech"},
		{pages.Query{Where: []string{"Due is 2026-12-22", "Stage is Open"}}, "Initech"},
		{pages.Query{Where: []string{"Due after today+1", "Due before today+10", "Stage is empty"}}, "Soon"},
		{pages.Query{Where: []string{"Due is 2026-12-22 15:30"}}, "Initech"},
		{pages.Query{Where: []string{"Due after 2026-12-22 18:00", "Due before 2026-12-23"}}, ""},
		{pages.Query{Where: []string{"Due is 2026-12-22T15:30:00"}}, "Initech"},
		{pages.Query{Where: []string{"Due before 2026-12-22 15:30"}}, ""},
		// Letters whose lower case has another length.
		{pages.Query{Where: []string{"Name is İİİ"}}, "İİİ"},
		{pages.Query{Where: []string{"NAME is Kaş İzmir"}}, "Kaş İzmir"},
		{pages.Query{Where: []string{"Name is ȺȺȺȺȺȺȺȺȺȺ"}}, ""},
		{pages.Query{Search: "MIA globex"}, "Globex"},
		{pages.Query{Sort: "Value", Limit: 2}, "Globex ACME"},
		{pages.Query{Sort: "Value desc", Limit: 2, Offset: 1}, "Globex Initech"},
	} {
		var got []string
		for _, r := range rows(t, a, ctx, p, tc.q) {
			got = append(got, cell(t, a, ctx, p, r.ID, "Name").(string))
		}
		if s := strings.Join(got, " "); s != tc.want {
			t.Errorf("%+v: %s", tc.q, s)
		}
	}
	r, err := a.Pages.QueryRows(ctx, p.ID, "deals", pages.Query{GroupBy: "Stage", Sum: "Value"})
	if err != nil || len(r.Groups) != 3 || r.Groups[0] != (pages.Group{Value: "Open", Count: 2, Sum: 1200}) {
		t.Errorf("groups %+v %v", r.Groups, err)
	}
	for _, w := range []string{"Stage", "Stage like x", "Name > 5", "Value > many", "Due before soon", "Due is 2026-12-22 |", "Stage is", "x is y"} {
		if _, err := a.Pages.QueryRows(ctx, p.ID, "deals", pages.Query{Where: []string{w}}); !refused(err) {
			t.Errorf("%q: %v", w, err)
		}
	}
}

func TestFilterOnAColumnMadeAgain(t *testing.T) {
	t.Parallel()
	a, ctx, b := setup(t)
	p, ev := deals(t, a, ctx, b)
	for _, in := range []pages.ColumnsInput{{Delete: []string{"Value"}}, {Add: []pages.ColumnInput{{Name: "Value", Type: "number"}}, Order: []string{"Value"}}} {
		if _, err := a.Pages.ChangeColumns(ctx, p.ID, "deals", in, user); err != nil {
			t.Fatal(err)
		}
	}
	id := ev.Rows[1].ID
	if _, err := a.Pages.UpdateRows(ctx, p.ID, "deals", []pages.RowEdit{{ID: id, Cells: map[string]any{"Value": 5.0}}}, user); err != nil {
		t.Fatal(err)
	}
	if got := rows(t, a, ctx, p, pages.Query{Where: []string{"Value is 5"}}); len(got) != 1 || got[0].ID != id {
		t.Fatalf("rows %+v", got)
	}
}
