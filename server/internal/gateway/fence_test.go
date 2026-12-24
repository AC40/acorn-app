package gateway

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestResultsAreFenced(t *testing.T) {
	s := &Service{}
	res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "page"}}}
	if got := s.fence(context.Background(), ApprovalInput{}, res); len(got.Content) != 1 {
		t.Fatal("fenced without a hook")
	}
	s.hooks.FromOutside = func(context.Context, ApprovalInput) (string, string) { return "BEGIN", "END" }
	got := s.fence(context.Background(), ApprovalInput{}, res)
	if len(got.Content) != 3 || got.Content[0].(*mcp.TextContent).Text != "BEGIN" || got.Content[2].(*mcp.TextContent).Text != "END" {
		t.Fatalf("%+v", got.Content)
	}
	if len(res.Content) != 1 {
		t.Fatal("the result itself was changed")
	}
	// A watch compares the plain text with the last one.
	if got := s.fence(context.WithValue(context.Background(), noWaitKey{}, true), ApprovalInput{}, res); len(got.Content) != 1 {
		t.Fatal("a watch got a fence")
	}
}
