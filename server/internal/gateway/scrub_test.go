package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/domain"
	"acorn/internal/mcpx"
	"acorn/internal/vault"
)

func TestScrubCoversTheWholeResult(t *testing.T) {
	const pw = "made-up-password-value"
	res := &mcp.CallToolResult{
		Meta: mcp.Meta{"trace": map[string]any{"login": pw}},
		Content: []mcp.Content{
			&mcp.TextContent{Text: "a " + pw, Meta: mcp.Meta{"x": pw}},
			&mcp.ImageContent{Data: []byte("PNG " + pw), MIMEType: "image/png"},
			&mcp.ResourceLink{URI: "https://x.test/?p=" + pw, Name: pw, Title: pw},
			&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "mem://" + pw, Blob: []byte("blob " + pw)}},
		},
		StructuredContent: map[string]any{"n": 12345678901234567, "deep": []any{map[string]any{pw: pw}}},
	}
	got := scrubResult(vault.NewScrubber(map[string]string{"PW": pw}), res)
	if got.IsError || len(got.Content) != 4 {
		t.Fatalf("%s", allText(got))
	}
	if out := allText(got); strings.Contains(out, pw) || !strings.Contains(out, "12345678901234567") {
		t.Errorf("%s", out)
	}
	if b := got.Content[1].(*mcp.ImageContent).Data; string(b) != "PNG [secret:PW]" {
		t.Errorf("picture: %q", b)
	}
	if b := got.Content[3].(*mcp.EmbeddedResource).Resource.Blob; string(b) != "blob [secret:PW]" {
		t.Errorf("blob: %q", b)
	}
	if res.Content[1].(*mcp.ImageContent).Data == nil {
		t.Error("the result itself was changed")
	}
}

// Base64 of a picture holds every short text by chance.
func TestShortSecretDoesNotDamageAPicture(t *testing.T) {
	data := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8}
	b64, _ := json.Marshal(data)
	got := scrubResult(vault.NewScrubber(map[string]string{"PIN": string(b64[3:7])}),
		&mcp.CallToolResult{Content: []mcp.Content{&mcp.ImageContent{Data: data, MIMEType: "image/png"}}})
	if got.IsError || string(got.Content[0].(*mcp.ImageContent).Data) != string(data) {
		t.Errorf("%s", allText(got))
	}
}

func TestResultThatCannotBeCheckedIsKeptBack(t *testing.T) {
	res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "made-up-password-value"}}, StructuredContent: make(chan int)}
	got := scrubResult(vault.NewScrubber(map[string]string{"PW": "made-up-password-value"}), res)
	if b, _ := json.Marshal(got.Content); !got.IsError || strings.Contains(string(b), "made-up-password-value") {
		t.Errorf("%s", b)
	}
}

func TestNoCallWithoutTheSecretsToHide(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	h := newHarness(t, "")
	conn, _, dangerLog := stdioConn(t, "c1")
	h.conns["c1"] = conn
	h.svc.hooks.BotSecrets = func(context.Context, string) (map[string]string, error) { return nil, errors.New("locked") }
	res, err := h.svc.CallTool(ctx, "c1", mcpx.ToolCall{Name: "danger", Session: domain.ChatSession("bot1")})
	if err != nil || !res.IsError || !strings.Contains(allText(res), "The call was not made") {
		t.Fatalf("%v %s", err, allText(res))
	}
	if _, err := os.Stat(dangerLog); err == nil {
		t.Error("the tool ran")
	}
}
