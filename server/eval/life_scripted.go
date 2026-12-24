package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"

	"acorn/eval/life"
)

// scriptedLife is an OpenAI-compatible provider without a model: one of the
// scripted assistants, which saves and forgets with the real memory tools. A
// life with it costs nothing and goes through the whole real server; its
// score is known beforehand, so it tests the driver.
type scriptedLife struct {
	a    life.Scripted
	srv  *http.Server
	URL  string
	next atomic.Int64
}

func startScriptedLife(a life.Scripted) (*scriptedLife, error) {
	b := &scriptedLife{a: a}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	b.URL = "http://" + ln.Addr().String()
	b.srv = &http.Server{Handler: http.HandlerFunc(b.serve)}
	go func() { _ = b.srv.Serve(ln) }()
	return b, nil
}

type toolUse struct {
	Name string
	Args map[string]any
}

func (b *scriptedLife) serve(w http.ResponseWriter, req *http.Request) {
	if strings.HasSuffix(req.URL.Path, "/models") {
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"scripted","object":"model","supported_parameters":["tools"]}]}`))
		return
	}
	var in struct {
		Stream   bool `json:"stream"`
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
		Tools []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
	}
	_ = json.NewDecoder(req.Body).Decode(&in)
	user, results := "", ""
	for _, m := range in.Messages {
		c, _ := json.Marshal(m.Content)
		var s string
		if json.Unmarshal(c, &s) != nil {
			var parts []struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(c, &parts)
			for _, p := range parts {
				s += p.Text + "\n"
			}
		}
		switch m.Role {
		case "user":
			user, results = s, ""
		case "tool":
			results += s + "\n"
		}
	}
	text, calls := b.say(user, results)
	var wire []map[string]any
	for i, c := range calls {
		name := ""
		for _, t := range in.Tools {
			if strings.HasSuffix(t.Function.Name, c.Name) {
				name = t.Function.Name
			}
		}
		if name == "" {
			continue
		}
		args, _ := json.Marshal(c.Args)
		wire = append(wire, map[string]any{"index": i, "id": fmt.Sprintf("call_%d", b.next.Add(1)), "type": "function", "function": map[string]any{"name": name, "arguments": string(args)}})
	}
	msg, end := map[string]any{"role": "assistant", "content": text}, "stop"
	if len(wire) > 0 {
		msg["tool_calls"], end = wire, "tool_calls"
	}
	use := map[string]any{"prompt_tokens": 100, "completion_tokens": 10}
	if !in.Stream {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": end}}, "usage": use})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, c := range []map[string]any{{"index": 0, "delta": msg}, {"index": 0, "delta": map[string]any{}, "finish_reason": end}} {
		j, _ := json.Marshal(map[string]any{"choices": []any{c}, "usage": use})
		fmt.Fprintf(w, "data: %s\n\n", j)
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

var memID = regexp.MustCompile(`"id"\s*:\s*"([^"]+)"`)

// say answers a message, or uses the memory tools first. A message can hold
// older ones before it (a handover), so the last text that is known counts.
func (b *scriptedLife) say(user, results string) (string, []toolUse) {
	at := 0
	// The end counts, because the subject of a mail can be a word of a chat.
	end := func(text string) int {
		if i := strings.LastIndex(user, text); i >= 0 {
			return i + len(text)
		}
		return 0
	}
	var ask *life.Ask
	var step *life.Step
	for _, a := range b.a.S.Asks {
		if i := end(a.Text); i > at {
			at, ask = i, a
		}
	}
	for _, p := range b.a.S.Parts {
		for _, st := range p.Steps {
			for _, e := range st.Events {
				text := e.Text
				switch e.Kind {
				case "mail":
					text = "New mail: " + e.Subject + "\n"
				case "event":
					text = e.Appt.Title
				}
				if i := end(text); i > at {
					at, ask, step = i, nil, st
				}
			}
		}
	}
	if ask != nil {
		return b.a.Answer(ask), nil
	}
	if step == nil {
		return nothing, nil
	}
	var calls []toolUse
	if results == "" {
		for _, f := range b.a.S.Facts {
			for i, v := range f.Values {
				if v.Step == step {
					calls = append(calls, toolUse{"memory_save", map[string]any{"content": b.a.Note(f, i)}})
				}
			}
		}
		if b.a.Kind != "hoarder" {
			for _, id := range step.Forget {
				calls = append(calls, toolUse{"memory_search", map[string]any{"query": id}})
			}
		}
	} else if len(step.Forget) > 0 && !strings.Contains(results, "Forgotten") {
		for _, chunk := range strings.Split(results, "{")[1:] {
			for _, id := range step.Forget {
				if m := memID.FindStringSubmatch(chunk); m != nil && strings.Contains(chunk, "("+id+")") {
					calls = append(calls, toolUse{"memory_forget", map[string]any{"id": m[1]}})
				}
			}
		}
	}
	if step.Kind == "chat" || len(calls) > 0 {
		return "Notiert.", calls
	}
	return nothing, nil
}
