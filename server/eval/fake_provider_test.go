package main

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const chatRequest = `{"stream":STREAM,"messages":[
	{"role":"system","content":"Be kind."},
	{"role":"user","content":"An older message"},
	{"role":"assistant","content":null,"tool_calls":[{"id":"a"}]},
	{"role":"tool","content":"older result"},
	{"role":"user","content":[{"type":"text","text":"Remember"},{"type":"text","text":"the milk"}]},
	{"role":"assistant","tool_calls":[{"id":"b"},{"id":"c"}]},
	{"role":"tool","content":"saved"},
	{"role":"tool","content":[{"type":"text","text":"found"}]}],
	"tools":[{"function":{"name":"acorn__memory_save"}},{"function":{"name":"shell"}}]}`

func postChat(t *testing.T, p *fakeProvider, stream string) string {
	t.Helper()
	resp, err := http.Post(p.URL+"/v1/chat/completions", "application/json", strings.NewReader(strings.Replace(chatRequest, "STREAM", stream, 1)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("%d %v %s", resp.StatusCode, err, b)
	}
	return string(b)
}

type wireMessage struct {
	Content   string
	ToolCalls []struct {
		ID       string
		Function struct{ Name, Arguments string }
	} `json:"tool_calls"`
}

func TestFakeProviderHandsOverTheChat(t *testing.T) {
	var got chat
	p, err := startFakeProvider(func(c chat) (string, []toolUse) { got = c; return "Done.", nil })
	if err != nil {
		t.Fatal(err)
	}
	defer p.Stop()
	postChat(t, p, "false")
	want := chat{System: "Be kind.", User: "Remember\nthe milk\n", Results: "saved\nfound\n\n", Calls: 2, Tools: []string{"acorn__memory_save", "shell"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestFakeProviderCallsToolsByTheirFullName(t *testing.T) {
	p, err := startFakeProvider(func(chat) (string, []toolUse) {
		return "Noted.", []toolUse{{"memory_save", map[string]any{"content": "milk"}}, {"shell", nil}, {"mail_send", nil}}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Stop()
	check := func(m wireMessage, end string) {
		t.Helper()
		if m.Content != "Noted." || end != "tool_calls" || len(m.ToolCalls) != 3 {
			t.Fatalf("%+v, %s", m, end)
		}
		if f := m.ToolCalls[0].Function; f.Name != "acorn__memory_save" || f.Arguments != `{"content":"milk"}` {
			t.Errorf("%+v", f)
		}
		if m.ToolCalls[1].Function.Name != "shell" || m.ToolCalls[0].ID == m.ToolCalls[1].ID {
			t.Errorf("%+v", m.ToolCalls)
		}
	}
	type answer struct {
		Choices []struct {
			Message, Delta wireMessage
			End            string `json:"finish_reason"`
		}
	}
	var plain answer
	if err := json.Unmarshal([]byte(postChat(t, p, "false")), &plain); err != nil {
		t.Fatal(err)
	}
	check(plain.Choices[0].Message, plain.Choices[0].End)

	lines := strings.Split(strings.TrimSpace(postChat(t, p, "true")), "\n\n")
	if len(lines) != 3 || lines[2] != "data: [DONE]" {
		t.Fatalf("%q", lines)
	}
	var first, last answer
	_ = json.Unmarshal([]byte(strings.TrimPrefix(lines[0], "data: ")), &first)
	_ = json.Unmarshal([]byte(strings.TrimPrefix(lines[1], "data: ")), &last)
	check(first.Choices[0].Delta, last.Choices[0].End)

	noTools := `{"messages":[{"role":"user","content":"Is this safe?"}]}`
	resp, err := http.Post(p.URL+"/v1/chat/completions", "application/json", strings.NewReader(noTools))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var bare answer
	if err := json.NewDecoder(resp.Body).Decode(&bare); err != nil || len(bare.Choices[0].Message.ToolCalls) > 0 || bare.Choices[0].End != "stop" {
		t.Errorf("a request without tools got %+v, %v", bare, err)
	}

	if got := p.Missed(); !reflect.DeepEqual(got, []string{"mail_send", "mail_send"}) {
		t.Errorf("missed %q", got)
	}
}
