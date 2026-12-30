package tools

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"acorn/internal/domain"
)

func init() {
	mergedTools["test_save"] = merged{forms: []string{"test_create", "test_update"}, pick: func(a Args) string {
		if a.Has("id") {
			return "test_update"
		}
		return "test_create"
	}}
	mergedTools["test_read"] = merged{forms: []string{"test_read", "test_list"}, pick: func(a Args) string {
		if a.Has("name") {
			return "test_read"
		}
		return "test_list"
	}}
}

func testForms(seen *[]Call) []Tool {
	form := func(name, title, class string, props Props, required ...string) Tool {
		return Tool{Name: name, Title: title, Class: domain.ToolClass{Effect: domain.Effect(class)}, Answer: Clean, InputSchema: Schema(props, required...), Always: true,
			Handler: func(_ context.Context, c Call) (Result, error) { *seen = append(*seen, c); return Text(name), nil }}
	}
	return Merge([]Tool{{Name: "test_other"},
		form("test_create", "Add it", "works", Props{"title": Str("t"), "list": Str("l"), "device": Str("d"), "secret": Str("s")}, "title"),
		form("test_update", "Change it", "works", Props{"id": Str("i"), "title": Str("t"), "done": Flag("x")}, "id", "title"),
	}, Tool{Name: "test_save", Title: "Add or change", Description: "d", Always: true}, Props{"title": Str("The title."), "secret": nil})[1:]
}

func TestAMergedToolRunsTheFormThatItsArgumentsMean(t *testing.T) {
	t.Parallel()
	for args, want := range map[string]string{
		`{"title":"a","list":"b"}`:                   `test_create {"list":"b","title":"a"}`,
		`{"title":"a","id":""}`:                      `test_create {"title":"a"}`,
		`{"title":"a","id":null,"done":false}`:       `test_create {"title":"a"}`,
		`{"id":"7","done":true}`:                     `test_update {"done":true,"id":"7"}`,
		`{"id":"7","device":"Mac","list":""}`:        `test_update {"id":"7"}`,
		`{"id":"7","taskId":"x","secret":"s"}`:       `test_update {"id":"7","secret":"s","taskId":"x"}`,
		`{"id":"7","list":"b"}`:                      "list does not go with",
		`{"title":"a","done":true}`:                  "done does not go with",
		`[]`:                                         "not valid",
		``:                                           `test_create {}`,
		`{"title":"a","list":[ ],"id":[ null , 1 ]}`: `test_update {"id":[null,1],"title":"a"}`,
	} {
		var seen []Call
		res, err := testForms(&seen)[0].Handler(context.Background(), Call{Session: domain.ChatSession("b"), Args: json.RawMessage(args)})
		got := res.Content[0].Text
		if len(seen) == 1 {
			got = seen[0].Tool.Name + " " + string(seen[0].Args)
			if seen[0].Tool.Title == "Add or change" || seen[0].BotID != "b" {
				t.Errorf("%s: the form was called as %+v", args, seen[0])
			}
		}
		if err != nil || !strings.Contains(got, want) || res.IsError == (len(seen) == 1) {
			t.Errorf("%s: got %q, %v, want %q", args, got, err, want)
		}
	}
}

func TestAMergedToolShowsOneSchemaAndKeepsItsOldNames(t *testing.T) {
	t.Parallel()
	var seen []Call
	ts := testForms(&seen)
	if got := Listed(ts); len(got) != 1 || got[0].Name != "test_save" || !got[0].Always {
		t.Fatalf("the bot is shown %+v", got)
	}
	s := partsOf(ts[0])
	if len(s.Properties) != 5 || s.Properties["secret"] != nil || !slices.Equal(s.Required, []string{"title"}) {
		t.Errorf("the schema has %v, and needs %v", s.Properties, s.Required)
	}
	for _, old := range ts[1:] {
		if !old.Unlisted || old.Always {
			t.Errorf("%s is listed", old.Name)
		}
		if res, _ := old.Handler(context.Background(), Call{}); res.Content[0].Text != old.Name {
			t.Errorf("%s ran %v", old.Name, res)
		}
	}
	joined := Merge([]Tool{{Name: "test_list", Description: "lists"}, {Name: "test_read", Description: "reads", Always: true}}, Tool{Name: "test_read"}, nil)
	if got := Listed(joined); len(joined) != 2 || len(got) != 1 || got[0].Name != "test_read" || got[0].Description != "reads" || !got[0].Always || len(got[0].Forms()) != 2 {
		t.Errorf("an old name that stands for more is shown as %+v", got)
	}
	if left := Merge(ts[:1], Tool{Name: "test_read"}, nil); len(left) != 1 {
		t.Errorf("without its forms there is %+v", left)
	}
	marked := EachForm(ts[0], func(f Tool) Tool {
		f.Handler = func(context.Context, Call) (Result, error) { return Text("fenced " + f.Name), nil }
		return f
	})
	res, _ := marked.Handler(context.Background(), Call{Args: json.RawMessage(`{"id":"1"}`)})
	plain, _ := ts[0].Handler(context.Background(), Call{Args: json.RawMessage(`{"id":"1"}`)})
	if res.Content[0].Text != "fenced test_update" || plain.Content[0].Text != "test_update" {
		t.Errorf("got %v and %v", res, plain)
	}
}

func TestWhereTheFormsDifferTheMergedToolClaimsNothing(t *testing.T) {
	t.Parallel()
	a := Tool{Name: "test_create", Kind: "apple", Class: domain.ToolClass{Effect: domain.Reads, AtOnce: true}, Answer: Clean}
	b := Tool{Name: "test_update", Kind: "apple", Class: domain.ToolClass{Effect: domain.Works}, Answer: Others}
	mixed := Merge([]Tool{a, b}, Tool{Name: "test_save"}, nil)[0]
	if mixed.Class != (domain.ToolClass{}) || !mixed.Answer.Marked() || mixed.Kind != "apple" {
		t.Errorf("got %+v", mixed)
	}
	b.Class, b.Answer = a.Class, a.Answer
	if same := Merge([]Tool{a, b}, Tool{Name: "test_save"}, nil)[0]; same.Class != a.Class || same.Answer != a.Answer {
		t.Errorf("got %+v", same)
	}
}

func TestNamesOfMergedTools(t *testing.T) {
	t.Parallel()
	for name, want := range map[string][2]string{
		"test_create": {"test_save", "test_save"}, "test_save": {"test_save", ""},
		"test_list": {"test_read", ""}, "test_read": {"test_read", ""}, "other": {"other", ""},
	} {
		if got := [2]string{ListedName(name), NewNameOf(name)}; got != want {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
	for _, c := range [][3]string{
		{"test_read", `{"name":"x"}`, "test_read"}, {"test_read", `{}`, "test_list"}, {"test_read", ``, "test_read"}, {"test_read", `[1]`, "test_read"},
		{"test_list", `{"name":"x"}`, "test_list"}, {"other", `{}`, "other"},
	} {
		if got := FormOf(c[0], json.RawMessage(c[1])); got != c[2] {
			t.Errorf("%v: got %s", c, got)
		}
	}
}

func TestASwitchThatIsNoSwitchIsNotLost(t *testing.T) {
	t.Parallel()
	var seen []Call
	only := func(name string) Tool {
		return Tool{Name: name, Title: name, InputSchema: Schema(Props{"name": Str("n")}), Handler: func(_ context.Context, c Call) (Result, error) { seen = append(seen, c); return Text(name), nil }}
	}
	tool := Merge([]Tool{only("test_read"), only("test_list")}, Tool{Name: "test_read"}, Props{"all": Flag("a")})[0]
	for args, want := range map[string]string{`{"all":true}`: "test_list", `{"all":"true","name":"x"}`: "test_read", `{"all":"some"}`: "all does not go with"} {
		if res, _ := tool.Handler(context.Background(), Call{Args: json.RawMessage(args)}); !strings.Contains(res.Content[0].Text, want) {
			t.Errorf("%s: %v", args, res)
		}
	}
}
