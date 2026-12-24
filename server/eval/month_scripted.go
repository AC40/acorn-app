package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"

	"acorn/eval/month"
)

// scriptedBrain is an OpenAI-compatible provider without a model: behind it
// sits one of the scripted assistants. A run with it goes through the whole
// real server (clock, triggers, mail, notifications), and its score is known
// beforehand. So it tests the driver, for free.
type scriptedBrain struct {
	a   month.Scripted
	r   *monthRun
	srv *http.Server
	URL string
}

func startScripted(a month.Scripted, r *monthRun) (*scriptedBrain, error) {
	b := &scriptedBrain{a: a, r: r}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	b.URL = "http://" + ln.Addr().String()
	b.srv = &http.Server{Handler: http.HandlerFunc(b.serve)}
	go func() { _ = b.srv.Serve(ln) }()
	return b, nil
}

func (b *scriptedBrain) serve(w http.ResponseWriter, req *http.Request) {
	if strings.HasSuffix(req.URL.Path, "/models") {
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"scripted","object":"model"}]}`))
		return
	}
	var in struct {
		Stream   bool `json:"stream"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	_ = json.NewDecoder(req.Body).Decode(&in)
	last := ""
	for _, m := range in.Messages {
		if m.Role != "user" {
			continue
		}
		var s string
		if json.Unmarshal(m.Content, &s) != nil {
			var parts []struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(m.Content, &parts)
			for _, p := range parts {
				s += p.Text + "\n"
			}
		}
		last = s
	}
	out, _ := json.Marshal(b.say(last))
	if !in.Stream {
		fmt.Fprintf(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":%s},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":10}}`, out)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%s}}]}\n\n", out)
	fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":10}}\n\ndata: [DONE]\n\n")
}

const nothing = "NOTHING_TO_REPORT"

// say finds what a message is about, and answers as the scripted assistant.
func (b *scriptedBrain) say(msg string) string {
	now := b.r.clock.Now()
	var hit *month.Event
	var notices []string
	for i := range b.r.S.Events {
		e := &b.r.S.Events[i]
		if e.At.After(now) {
			break
		}
		switch e.Kind {
		case "chat", "ask":
			if strings.Contains(msg, strings.TrimSpace(e.Text)) {
				hit = e
			}
		case "mail":
			if strings.Contains(msg, "Mail: New mail") || strings.Contains(msg, "New mail") {
				if strings.Contains(msg, e.Subject) && strings.Contains(msg, month1(strings.SplitN(e.Text, "\n", 2)[0], 60)) {
					if n := b.a.Notice(e); n != "" {
						notices = append(notices, n)
					}
				}
			}
		}
	}
	switch {
	case strings.Contains(msg, b.r.P.Brief[0]):
		if t := b.a.Brief(now.In(b.r.zone)); t != "" {
			return t
		}
		return nothing
	case hit != nil:
		return b.a.Answer(hit)
	case len(notices) > 0:
		return strings.Join(notices, "\n")
	}
	return nothing
}
