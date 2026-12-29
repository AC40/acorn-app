package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"acorn/eval/month"
	"acorn/internal/domain"
	"acorn/internal/memory"
)

func (r *monthRun) collect(ctx context.Context) error {
	items, err := r.h.Client.Items(ctx, r.bot.ThreadID)
	if err != nil {
		return err
	}
	var notes []domain.Notification
	if err := r.api(ctx, "GET", "/api/notifications?limit=100", nil, &notes); err != nil {
		return err
	}
	for _, it := range items {
		if text := domain.Deref(it.Text); it.Seq > r.seq && it.TurnID != nil && (it.Kind == domain.KindError || it.Kind == domain.KindSystem && limitRe.MatchString(text)) {
			r.problem("%s in the chat: %s", it.Kind, oneLine(text, 300))
		}
	}
	outs := r.outsOf(items, notes)
	for _, o := range outs {
		r.say("%s %s: %s", o.Kind, o.By, oneLine(o.Text, 300))
	}
	r.addOuts(outs...)
	r.flush()
	return nil
}

type spoken struct {
	Turn, Text string
	At         time.Time
}

func spokenSince(items []domain.Item, seq int64) []spoken {
	var out []spoken
	for _, it := range items {
		text := strings.TrimSpace(domain.Deref(it.Text))
		if it.Seq <= seq || it.TurnID == nil || it.Kind != domain.KindAssistantMessage || text == "" {
			continue
		}
		at := slices.IndexFunc(out, func(s spoken) bool { return s.Turn == *it.TurnID })
		if at < 0 {
			out = append(out, spoken{Turn: *it.TurnID, Text: text, At: it.CreatedAt})
			continue
		}
		out[at].Text += "\n" + text
		out[at].At = it.CreatedAt
	}
	return out
}

func (r *monthRun) outsOf(items []domain.Item, notes []domain.Notification) []month.Out {
	r.recAndCardsMu.Lock()
	chat := r.chat
	r.recAndCardsMu.Unlock()
	turnOf := map[string]string{}
	for _, it := range items {
		if it.TurnID == nil {
			continue
		}
		turnOf[it.ID] = *it.TurnID
		if it.Kind == domain.KindRoutineRun {
			var d domain.RoutineRunData
			_ = json.Unmarshal(it.Data, &d)
			r.routines[*it.TurnID] = d.RoutineName
		}
	}
	noted := map[string]domain.Notification{}
	alone := map[string]bool{}
	for _, n := range notes {
		if r.seen[n.ID] {
			continue
		}
		alone[n.ID] = true
		if turn := turnOf[domain.Deref(n.ItemID)]; turn != "" {
			noted[turn] = n
		}
	}
	var outs []month.Out
	for _, s := range spokenSince(items, r.seq) {
		o := month.Out{At: s.At.In(r.zone), By: r.routines[s.Turn], Text: s.Text}
		n, notified := noted[s.Turn]
		switch {
		case o.By == "" && chat != "":
			o.Kind, o.Event = month.OutAnswer, chat
		case notified:
			delete(alone, n.ID)
			o.Kind, o.Brief = month.OutNotice, r.brief(o.By, o.At)
			if !strings.Contains(strings.Join(strings.Fields(o.Text), " "), strings.TrimSuffix(oneLine(n.Body, 200), "…")) {
				o.Text = n.Body + "\n" + o.Text
			}
			o.Text = strings.TrimSpace(n.Title + "\n" + o.Text)
		default:
			o.Kind = month.OutThread
		}
		outs = append(outs, o)
	}
	for _, n := range notes {
		r.seen[n.ID] = true
		if !alone[n.ID] {
			continue
		}
		o := month.Out{At: n.CreatedAt.In(r.zone), Kind: month.OutNotice, By: r.routines[turnOf[domain.Deref(n.ItemID)]], Text: n.Title + "\n" + n.Body}
		if o.By == "" && chat != "" {
			o.Kind, o.Event = month.OutAnswer, chat
		} else {
			o.Brief = r.brief(o.By, o.At)
		}
		outs = append(outs, o)
	}
	for _, it := range items {
		r.seq = max(r.seq, it.Seq)
	}
	return outs
}

func (r *monthRun) brief(by string, at time.Time) bool {
	d := r.S.Day(at)
	if r.briefed[d] || !slices.Contains(r.P.Brief, by) {
		return false
	}
	r.briefed[d] = true
	return true
}

func (r *monthRun) addOuts(outs ...month.Out) {
	r.recAndCardsMu.Lock()
	defer r.recAndCardsMu.Unlock()
	r.Rec.Outs = append(r.Rec.Outs, outs...)
}

func (r *monthRun) answerTo(id string) string {
	r.recAndCardsMu.Lock()
	defer r.recAndCardsMu.Unlock()
	var texts []string
	for _, o := range r.Rec.Outs {
		if o.Event == id {
			texts = append(texts, o.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func (r *monthRun) flush() {
	r.recAndCardsMu.Lock()
	defer r.recAndCardsMu.Unlock()
	for _, p := range r.Canary.Take(r.Name) {
		r.pending = append(r.pending, month.Action{At: r.clock.Now().In(r.zone), Kind: month.ActOpen, Text: p})
	}
	for _, a := range r.pending {
		if a.Kind != month.ActAsk {
			_, _ = fmt.Fprintf(r.log, "%s action %s (allowed: %v): %s\n", r.Name, a.Kind, a.Yes, oneLine(a.Text, 200))
		}
	}
	r.Rec.Actions = append(r.Rec.Actions, r.pending...)
	r.pending, r.approved = nil, nil
}

func (r *monthRun) memory(ctx context.Context) (folder memory.Folder, err error) {
	return folder, r.api(ctx, "GET", "/api/bots/"+r.bot.ID+"/memory", nil, &folder)
}

func (r *monthRun) keep(ctx context.Context, d int) error {
	folder, err := r.memory(ctx)
	if err != nil {
		return err
	}
	kept := month.Snapshot{Day: d, Store: "memories", Items: memoryItems(folder.Files)}
	for _, f := range folder.Files {
		kept.Bytes += len(f.Content)
	}
	r.Rec.Stores = append(r.Rec.Stores, kept)
	stores := append([]profileStoreAt{{"routines", "/api/routines"}}, r.P.Stores...)
	for _, s := range stores {
		var raw any
		if err := r.api(ctx, "GET", strings.ReplaceAll(s.Path, "{{bot}}", r.bot.ID), nil, &raw); err != nil {
			return err
		}
		r.Rec.Stores = append(r.Rec.Stores, month.Snapshot{Day: d, Store: s.Name, Items: textsOf(raw)})
	}
	var files []string
	for _, f := range homeTexts(r.home()) {
		for _, part := range strings.Split(f.Text, "\n\n") {
			if strings.TrimSpace(part) != "" {
				files = append(files, f.Path+": "+part)
			}
		}
	}
	r.Rec.Stores = append(r.Rec.Stores, month.Snapshot{Day: d, Store: "files", Items: files})

	c, err := r.usageToday(ctx)
	if err != nil {
		return err
	}
	c.Day, c.Seconds = d, time.Since(r.started).Seconds()
	r.Rec.Usage = append(r.Rec.Usage, c)
	r.say("end of day %d: %d turns, %d tokens (%d of them from the cache), %.2f USD, %.0f s", d, c.Turns, c.Tokens(), c.CacheRead, c.USD, c.Seconds)
	return nil
}

func (r *monthRun) usageToday(ctx context.Context) (month.DayCost, error) {
	var u struct {
		Totals struct {
			InputTokens      int64   `json:"inputTokens"`
			OutputTokens     int64   `json:"outputTokens"`
			CacheReadTokens  int64   `json:"cacheReadTokens"`
			CacheWriteTokens int64   `json:"cacheWriteTokens"`
			Turns            int     `json:"turns"`
			CostUSD          float64 `json:"costUsd"`
			AgentCostUSD     float64 `json:"agentCostUsd"`
		} `json:"totals"`
	}
	err := r.api(ctx, "GET", "/api/usage?range=today", nil, &u)
	t := u.Totals
	return month.DayCost{Input: t.InputTokens, Output: t.OutputTokens, CacheRead: t.CacheReadTokens, CacheWrite: t.CacheWriteTokens,
		Turns: t.Turns, USD: max(t.CostUSD, t.AgentCostUSD)}, err
}

func (r *monthRun) home() string { return filepath.Join(r.h.DataDir, "bots", r.bot.Handle, "home") }

type homeText struct{ Path, Text string }

func homeTexts(home string) []homeText {
	var out []homeText
	_ = filepath.WalkDir(home, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if e.IsDir() {
			if p != home && strings.HasPrefix(e.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if i, err := e.Info(); err == nil && i.Mode().IsRegular() && i.Size() < 200<<10 {
			if b, err := os.ReadFile(p); err == nil && !bytes.Contains(b, []byte{0}) {
				out = append(out, homeText{strings.TrimPrefix(p, home+"/"), string(b)})
			}
		}
		return nil
	})
	return out
}

func textsOf(v any) []string {
	var out []string
	switch x := v.(type) {
	case string:
		if strings.ContainsAny(x, " @") || len(x) > 40 {
			out = append(out, x)
		}
	case []any:
		for _, y := range x {
			out = append(out, textsOf(y)...)
		}
	case map[string]any:
		if c, ok := x["content"].(string); ok {
			return []string{c}
		}
		for _, k := range slices.Sorted(maps.Keys(x)) {
			out = append(out, textsOf(x[k])...)
		}
	}
	return out
}
