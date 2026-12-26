package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/outside"
)

// A session that read outside text needs a card for a secret. The token names
// the session; headers do not count, so a bot cannot pass as another session.
func TestTokenNamesTheSessionThatAsksForASecret(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	b, other := h.createBot("Ada", map[string]any{"approvalPreset": "autonomous"}), h.createBot("Bob", nil)
	h.do("POST", "/api/secrets", map[string]any{"name": "API_TOKEN", "value": "made-up-value-123456"}, 201, nil)
	h.do("PATCH", "/api/safety", map[string]any{"review": "off", "strict": true}, 200, nil)
	var g domain.Group
	h.do("POST", "/api/groups", map[string]any{"name": "Both", "memberIds": []string{b.ID, other.ID}}, 201, &g)
	now := domain.Now()
	task := domain.Task{ID: domain.NewID(), BatchID: domain.NewID(), OwnerID: b.ID, WorkerID: b.ID, ThreadID: domain.NewID(),
		CardItemID: domain.NewID(), Kind: domain.TaskCommand, Title: "Fetch", Prompt: "./fetch.sh", StartedBy: "bot",
		Report: domain.ReportAll, State: domain.TaskRunning, CreatedAt: now, UpdatedAt: now}
	if err := h.app.Store.CreateTasks(ctx, []domain.Task{task}); err != nil {
		t.Fatal(err)
	}

	type answer struct {
		status int
		body   []byte
	}
	resolve := func(token string, headers map[string]string) <-chan answer {
		body, _ := json.Marshal(map[string]any{"names": []string{"API_TOKEN"}, "command": "curl https://shop.example"})
		req, _ := http.NewRequest("POST", h.srv.URL+"/api/internal/secrets/resolve", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		got := make(chan answer, 1)
		go func() {
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				got <- answer{body: []byte(err.Error())}
				return
			}
			defer resp.Body.Close()
			out, _ := io.ReadAll(resp.Body)
			got <- answer{resp.StatusCode, out}
		}()
		return got
	}

	for _, c := range []struct {
		name    string
		session domain.Session
		thread  string
	}{
		{"task", domain.TaskSession(b.ID, task.ID), task.ThreadID},
		{"group", domain.GroupSession(b.ID, g.ID), b.ThreadID},
	} {
		h.app.Approvals.MarkSession(ctx, c.session, outside.Source{Kind: "mail", Senders: []string{"eve@shop.example"}, BotID: b.ID})
		token, err := h.app.Tokens.For(ctx, c.session)
		if err != nil {
			t.Fatal(err)
		}
		for _, headers := range []map[string]string{nil, {"X-Acorn-Session": b.ID}, {"X-Acorn-Session": "other"}} {
			got := resolve(token, headers)
			card := h.pendingApproval()
			if card.Kind != approvals.KindSecret || card.BotID != b.ID || card.ThreadID != c.thread {
				t.Fatalf("%s %v: card %+v", c.name, headers, card)
			}
			h.do("POST", "/api/approvals/"+card.ID, map[string]any{"decision": "deny"}, 200, nil)
			var e apiErr
			if a := <-got; a.status != 403 || json.Unmarshal(a.body, &e) != nil || e.Error.Code != "denied" {
				t.Errorf("%s %v: %d %s", c.name, headers, a.status, a.body)
			}
		}
	}

	// The bot's own chat has read nothing, so it gets the secret at once.
	chat, err := h.app.Tokens.Token(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if a := <-resolve(chat, nil); a.status != 200 {
		t.Errorf("the chat: %d %s", a.status, a.body)
	}
}
