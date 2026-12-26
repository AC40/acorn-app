package tools

import (
	"context"
	"errors"
	"testing"

	"acorn/internal/domain"
)

type list []Tool

func (l list) ToolsFor(context.Context, string) ([]Tool, error) { return l, nil }

type broken struct{}

func (broken) ToolsFor(context.Context, string) ([]Tool, error) { return nil, errors.New("broken") }

func TestJoin(t *testing.T) {
	ctx := context.Background()
	a, b := list{{Name: "a"}, {Name: "b"}}, list{{Name: "c"}}
	ts, err := Join(a, Join(), b).ToolsFor(ctx, "bot")
	if err != nil || len(ts) != 3 || ts[0].Name != "a" || ts[2].Name != "c" {
		t.Errorf("got %+v %v", ts, err)
	}
	// Half a tool set would look like tools that were taken away.
	if ts, err := Join(a, broken{}).ToolsFor(ctx, "bot"); err == nil || ts != nil {
		t.Errorf("got %+v %v", ts, err)
	}
}

// The key of a session decides where a tool acts, so no two kinds of session
// may have the same one.
func TestSessionKeys(t *testing.T) {
	seen := map[string]string{}
	for what, s := range map[string]domain.Session{
		"the chat":        domain.ChatSession("ada"),
		"a routine":       domain.RoutineSession("ada", "1"),
		"a side chat":     domain.SideSession("ada", "1"),
		"a front session": domain.FrontSession("ada", 1),
		"a task":          domain.TaskSession("ada", "1"),
		"a group":         domain.GroupSession("ada", "1"),
		"another bot":     domain.SideSession("ben", "1"),
	} {
		key := Call{Session: s}.String()
		if other, ok := seen[key]; ok {
			t.Errorf("%s and %s are both %q", what, other, key)
		}
		seen[key] = what
		// The answers beside a turn are no side chat that somebody opened.
		if (s.SideID() != "") != (s.Kind == domain.SessionSide) {
			t.Errorf("the side chat of %s is %q", what, s.SideID())
		}
	}
}

func TestCallInTheContext(t *testing.T) {
	ctx := context.Background()
	if c := CallOf(ctx); !c.IsZero() || c.TurnID != "" {
		t.Errorf("a call out of nowhere: %+v", c)
	}
	in := WithCall(ctx, Call{Session: domain.SideSession("ada", "s"), TurnID: "t"})
	if c := CallOf(in); c.Session != domain.SideSession("ada", "s") || c.TurnID != "t" {
		t.Errorf("got %+v", c)
	}
}
