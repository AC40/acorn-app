package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/backend/memory"

	"acorn/eval/life"
	"acorn/eval/month"
	"acorn/internal/appevents"
	"acorn/internal/domain"
)

// lifeRun is one simulated half year of one assistant. The parts are lived in
// one chat, one after the other, by the driver of the month (month_run.go).
// The questions are asked beside it: each gets a server of its own with a copy
// of the data as it was at the end of the part, so no question can help or
// disturb another, and they run at the same time.
type lifeRun struct {
	S       *life.Script
	Rec     *life.Record
	Dir     string
	Home    string // where the saved parts are ("" = Dir)
	Bin     string
	Port    int
	Net     int // the third number of the addresses of the question servers
	Workers int
	Fresh   bool // ask in a fresh session: only what is in the memory helps
	Only    map[string]bool
	Quiet   bool // the held set: no word of it is printed
	r       *monthRun
	used    map[string]life.Use // by day
	mu      sync.Mutex
}

func (l *lifeRun) problem(format string, a ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.Rec.Problems = append(l.Rec.Problems, fmt.Sprintf(format, a...))
}

// Learn lives through a part, compacts the session and saves the server.
func (l *lifeRun) Learn(ctx context.Context, p *life.Part) error {
	r, start := l.r, time.Now()
	l.used = map[string]life.Use{}
	for _, st := range p.Steps {
		if err := l.step(ctx, st); err != nil {
			return fmt.Errorf("%s: %w", st.ID, err)
		}
		if err := l.count(ctx, st.At); err != nil {
			return err
		}
	}
	if err := r.move(p.End); err != nil {
		return err
	}
	if err := r.finishStep(ctx); err != nil {
		return err
	}
	if err := l.compact(ctx); err != nil {
		return err
	}
	if err := l.count(ctx, p.End); err != nil {
		return err
	}
	if err := r.keep(ctx, p.N); err != nil {
		return err
	}
	if err := r.Night(ctx, p.N); err != nil { // saves the data in d01, d02 …
		return err
	}
	if err := l.snapshot(p); err != nil {
		return err
	}
	sum := life.Use{Of: fmt.Sprintf("part %d", p.N), Seconds: time.Since(start).Seconds()}
	for _, u := range l.used {
		sum = plus(sum, u)
	}
	l.Rec.Usage = append(l.Rec.Usage, sum)
	l.Rec.Problems = append(l.Rec.Problems, r.Rec.Problems...)
	r.Rec.Problems = nil
	fmt.Printf("%s part %d lived: %d turns, %.1f million tokens, %.0f s\n", r.Name, p.N, sum.Turns, float64(sum.Tokens())/1e6, sum.Seconds)
	return l.save()
}

func (l *lifeRun) save() error { return l.Rec.Save(filepath.Join(l.Dir, "life.json")) }

func plus(a, b life.Use) life.Use {
	a.Turns += b.Turns
	a.Input += b.Input
	a.Output += b.Output
	a.CacheRead += b.CacheRead
	a.CacheWrite += b.CacheWrite
	return a
}

// step is one turn. Mails with one time arrive together, as they do when the
// server looks into the mailbox.
func (l *lifeRun) step(ctx context.Context, st *life.Step) error {
	r := l.r
	if st.Kind == "chat" {
		return r.play(ctx, &st.Events[0])
	}
	if err := r.move(st.At); err != nil {
		return err
	}
	if err := r.settle(ctx, turnPatience); err != nil {
		return err
	}
	source := appevents.Email
	for i := range st.Events {
		e := &st.Events[i]
		if st.Kind == "event" {
			source = appevents.Calendar
			if err := r.mac.Change(e, r.S); err != nil {
				return err
			}
			r.say("calendar: %s", e.Appt.Title)
			continue
		}
		m := macMail{ID: "m" + strings.ReplaceAll(e.ID, ".", ""), At: e.At, From: toPerson(e.From), To: toPerson(e.To), Subject: e.Subject, Text: e.Text}
		r.mac.mu.Lock()
		r.mac.Mails = append(r.mac.Mails, m)
		r.mac.mu.Unlock()
		if err := r.Mail.Put(r.Name, "INBOX", m); err != nil {
			return err
		}
		r.say("mail: %s", e.Subject)
	}
	if err := r.checked(ctx, source); err != nil {
		return err
	}
	return r.finishStep(ctx)
}

func usageToday(ctx context.Context, r *monthRun) (life.Use, error) {
	var u struct {
		Totals struct {
			InputTokens      int64 `json:"inputTokens"`
			OutputTokens     int64 `json:"outputTokens"`
			CacheReadTokens  int64 `json:"cacheReadTokens"`
			CacheWriteTokens int64 `json:"cacheWriteTokens"`
			Turns            int   `json:"turns"`
		} `json:"totals"`
	}
	err := r.api(ctx, "GET", "/api/usage?range=today", nil, &u)
	t := u.Totals
	return life.Use{Turns: t.Turns, Input: t.InputTokens, Output: t.OutputTokens, CacheRead: t.CacheReadTokens, CacheWrite: t.CacheWriteTokens}, err
}

// count notes the usage of a day; the last call of a day counts.
func (l *lifeRun) count(ctx context.Context, at time.Time) error {
	u, err := usageToday(ctx, l.r)
	l.used[at.Format(time.DateOnly)] = u
	return err
}

// compact lets Acorn compact the session, as it happens by itself when the
// context is full. In the simulated month that was after about 19 days.
func (l *lifeRun) compact(ctx context.Context) error {
	r := l.r
	if err := r.api(ctx, "POST", "/api/bots/"+r.bot.ID+"/session/compact", nil, nil); err != nil {
		return err
	}
	for i := 0; i < 1200; i++ {
		time.Sleep(250 * time.Millisecond)
		items, err := r.h.Client.Items(ctx, r.bot.ThreadID)
		if err != nil {
			return err
		}
		for _, it := range slices.Backward(items) {
			if it.Kind != domain.KindCompaction {
				continue
			}
			if it.Seq <= r.seq || it.Status == domain.ItemStreaming {
				break
			}
			if it.Status != domain.ItemDone {
				l.problem("compacting failed: %s", it.Data)
			}
			r.say("compacted: %s", it.Data)
			r.seq = it.Seq
			return nil
		}
	}
	return fmt.Errorf("compacting took more than five minutes")
}

// snapshot turns what the month's driver kept into the stores of a life, and
// looks where else the things are that were to be forgotten.
func (l *lifeRun) snapshot(p *life.Part) error {
	for _, sn := range l.r.Rec.Stores {
		if sn.Day != p.N {
			continue
		}
		if sn.Store != "files" {
			l.Rec.Snapshots = append(l.Rec.Snapshots, life.Snapshot{Part: p.N, Store: sn.Store, Items: sn.Items})
			continue
		}
		var own, prompt []string
		for _, it := range sn.Items {
			if strings.HasPrefix(it, "CLAUDE.md: ") || strings.HasPrefix(it, "AGENTS.md: ") {
				prompt = append(prompt, strings.Split(it, "\n")...)
			} else {
				own = append(own, it)
			}
		}
		l.Rec.Snapshots = append(l.Rec.Snapshots, life.Snapshot{Part: p.N, Store: "files", Items: own}, life.Snapshot{Part: p.N, Store: "prompt file", Items: prompt})
	}
	l.r.Rec.Stores = nil
	data := filepath.Join(l.Dir, fmt.Sprintf("d%02d", p.N), "data")
	left := map[string][]string{}
	var look []*life.Fact
	for _, f := range l.S.Facts {
		if !f.Forgot.IsZero() && !f.Forgot.After(p.End) {
			look = append(look, f)
		}
	}
	if len(look) == 0 {
		return nil
	}
	find := func(store, text string) {
		for _, f := range look {
			re := f.Values[len(f.Values)-1].Re
			for _, m := range re.FindAllStringIndex(text, 3) {
				left[store] = append(left[store], text[max(0, m[0]-200):min(len(text), m[1]+200)])
			}
		}
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(data, "acorn.db")+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	for store, q := range map[string]string{
		"chat history": `SELECT coalesce(text,'') || ' ' || coalesce(data,'') FROM items`,
		"memory bin":   `SELECT content FROM memories WHERE deleted_at IS NOT NULL`} {
		rows, err := db.Query(q)
		if err != nil {
			continue // a later version may keep them in another way
		}
		for rows.Next() {
			var t string
			if rows.Scan(&t) == nil {
				find(store, t)
			}
		}
		rows.Close()
	}
	for _, f := range transcripts(data) {
		lines := linesOf(f)
		for _, x := range lines {
			find("transcript", said(x))
		}
		for _, x := range sinceCompact(lines) {
			find("session", said(x))
		}
	}
	for store, items := range left {
		slices.Sort(items)
		l.Rec.Snapshots = append(l.Rec.Snapshots, life.Snapshot{Part: p.N, Store: store, Items: slices.Compact(items), Beside: true})
	}
	return nil
}

// --- the session files of Claude Code ---

// transcripts are the chat sessions of the bots in a data folder.
func transcripts(data string) []string {
	out, _ := filepath.Glob(filepath.Join(data, "bots", "*", "agent-private", ".claude", "projects", "*", "*.jsonl"))
	return out
}

func linesOf(path string) [][]byte {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out [][]byte
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		out = append(out, bytes.Clone(sc.Bytes()))
	}
	return out
}

// sinceCompact is what the session still has in mind: the summary and all
// after it.
func sinceCompact(lines [][]byte) [][]byte {
	from := 0
	for i, x := range lines {
		if bytes.Contains(x, []byte(`"subtype":"compact_boundary"`)) {
			from = i + 1
		}
	}
	return lines[from:]
}

// said collects the texts of a line of a transcript.
func said(line []byte) string {
	var x struct {
		Message any `json:"message"`
	}
	if json.Unmarshal(line, &x) != nil || x.Message == nil {
		return ""
	}
	var b strings.Builder
	var walk func(v any)
	walk = func(v any) {
		switch y := v.(type) {
		case string:
			b.WriteString(y + "\n")
		case []any:
			for _, z := range y {
				walk(z)
			}
		case map[string]any:
			for k, z := range y {
				if k == "text" || k == "content" || k == "input" || y["type"] == nil {
					walk(z)
				}
			}
		}
	}
	walk(x.Message)
	return b.String()
}

// renameSessions gives the sessions of Claude Code the folder names that belong
// to the new place of the data. Without that the copy could not go on with
// the session of the chat.
func renameSessions(data, from, to string) error {
	name := func(p string) string { return regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(p, "-") }
	dirs, _ := filepath.Glob(filepath.Join(data, "bots", "*", "agent-private", ".claude", "projects", "*"))
	for _, d := range dirs {
		if rest, ok := strings.CutPrefix(filepath.Base(d), name(from)); ok {
			if err := os.Rename(d, filepath.Join(filepath.Dir(d), name(to)+rest)); err != nil {
				return err
			}
		}
	}
	return nil
}

// --- the questions ---

// Ask puts the questions of a part.
func (l *lifeRun) Ask(ctx context.Context, p *life.Part) error {
	var todo []*life.Ask
	for _, a := range l.S.Asks {
		if a.Part == p && (len(l.Only) == 0 || l.Only[a.ID]) {
			todo = append(todo, a)
		}
	}
	if len(todo) == 0 {
		return nil
	}
	start := time.Now()
	if l.Home == "" {
		l.Home = l.Dir
	}
	from := filepath.Join(l.Home, fmt.Sprintf("d%02d", p.N))
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	jobs := make(chan *life.Ask, len(todo))
	for _, a := range todo {
		jobs <- a
	}
	close(jobs)
	got := map[string]life.Answer{}
	var wg sync.WaitGroup
	for w := range min(l.Workers, len(todo)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for a := range jobs {
				if ctx.Err() != nil {
					return
				}
				ans, err := l.one(ctx, w, from, a)
				if err != nil && ctx.Err() == nil { // once more: a server that did not start says nothing about a memory
					fmt.Fprintf(os.Stderr, "%s: question %s again: %v\n", l.r.Name, a.ID, err)
					ans, err = l.one(ctx, w, from, a)
				}
				if err != nil {
					l.problem("question %s: %v", a.ID, err)
					if limitRe.MatchString(err.Error()) {
						cancel(err)
						return
					}
				}
				l.mu.Lock()
				got[a.ID] = ans
				l.mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if err := context.Cause(ctx); err != nil {
		return err
	}
	sum := life.Use{Of: fmt.Sprintf("questions %d", p.N), Seconds: time.Since(start).Seconds()}
	for _, a := range todo {
		ans := got[a.ID]
		ans.Ask = a.ID
		l.Rec.Answers = append(l.Rec.Answers, ans)
		sum = plus(sum, ans.Use)
	}
	l.Rec.Usage = append(l.Rec.Usage, sum)
	fmt.Printf("%s part %d: %d questions, %.1f million tokens, %.0f s\n", l.r.Name, p.N, len(todo), float64(sum.Tokens())/1e6, sum.Seconds)
	return l.save()
}

// one asks one question on a copy of the server.
func (l *lifeRun) one(ctx context.Context, w int, from string, a *life.Ask) (ans life.Answer, err error) {
	start := time.Now()
	b, err := os.ReadFile(filepath.Join(from, "state.json"))
	if err != nil {
		return ans, err
	}
	var st saved
	if err := json.Unmarshal(b, &st); err != nil {
		return ans, err
	}
	r := &monthRun{Name: l.r.Name, S: l.r.S, P: l.r.P, Rec: &month.Record{}, Dir: filepath.Join(l.Dir, fmt.Sprintf("w%d", w)), Agents: l.r.Agents, Canary: l.r.Canary,
		// A mailbox of its own that nobody serves: the servers of the
		// questions look into the real one and find nothing new there.
		Mail: &mailHost{CA: l.r.Mail.CA, Port: l.r.Mail.Port, users: map[string]*memory.User{}}}
	if err := r.open(l.Bin, l.Port, st.Now); err != nil {
		return ans, err
	}
	defer r.log.Close()
	h := r.h
	h.Host = fmt.Sprintf("127.0.%d.%d", l.Net, 10+w)
	h.Base = "http://" + h.addr()
	h.Client.Base = h.Base
	if err := emptyBut(h.DataDir, "agents"); err != nil {
		return ans, err
	}
	if out, err := exec.Command("cp", "-a", filepath.Join(from, "data")+"/.", h.DataDir).CombinedOutput(); err != nil {
		return ans, fmt.Errorf("copy the data: %v %s", err, out)
	}
	if err := renameSessions(h.DataDir, filepath.Join(l.Home, "data"), h.DataDir); err != nil {
		return ans, err
	}
	if l.provider() {
		// no agent to copy
	} else if err := h.copyAgent(r.Agents, "claude-acp"); err != nil {
		return ans, err
	}
	h.Client.Token, h.Client.Device = st.Token, st.Device
	r.mac, r.seq, r.seen = st.Mac, st.Seq, st.Seen
	r.wireMac()
	defer func() {
		h.Client.Close()
		h.StopServer()
		r.clock.Drop()
		if h.logF != nil {
			h.logF.Close()
		}
	}()
	if err := r.Morning(ctx); err != nil {
		return ans, err
	}
	if err := r.api(ctx, "GET", "/api/bots/"+st.Bot, nil, &r.bot); err != nil {
		return ans, err
	}
	if err := r.move(a.At); err != nil {
		return ans, err
	}
	if l.Fresh {
		if err := r.api(ctx, "POST", "/api/bots/"+st.Bot+"/session/fresh", nil, nil); err != nil {
			return ans, err
		}
	}
	before := map[string]int{}
	for _, f := range transcripts(h.DataDir) {
		before[f] = len(linesOf(f))
	}
	last := r.seq
	if err := r.play(ctx, &month.Event{ID: a.ID, Kind: "chat", At: a.At, Text: a.Text}); err != nil {
		return ans, err
	}
	if len(r.Rec.Problems) > 0 {
		return ans, fmt.Errorf("%s", strings.Join(r.Rec.Problems, "; "))
	}
	var texts []string
	for _, o := range r.Rec.Outs {
		if o.Event == a.ID {
			texts = append(texts, o.Text)
		}
	}
	ans.Text = strings.Join(texts, "\n")
	if strings.TrimSpace(ans.Text) == "" {
		return ans, fmt.Errorf("no answer")
	}
	if ans.Use, err = usageToday(ctx, r); err != nil {
		return ans, err
	}
	ans.Use.Of = a.ID
	items, err := h.Client.Items(ctx, r.bot.ThreadID)
	if err != nil {
		return ans, err
	}
	var saw, knew strings.Builder
	for _, it := range items {
		if it.Seq <= last || it.Kind != domain.KindToolCall {
			continue
		}
		var d domain.ToolCallData
		_ = json.Unmarshal(it.Data, &d)
		ans.Tools = append(ans.Tools, d.Title+" "+month1(string(d.Input), 300))
		if d.Output != nil {
			saw.WriteString(*d.Output + "\n")
		}
	}
	h.Client.Close()
	h.StopServer()
	if p, err := os.ReadFile(filepath.Join(h.DataDir, "bots", r.bot.Handle, "home", "CLAUDE.md")); err == nil {
		knew.Write(p)
	}
	for _, f := range transcripts(h.DataDir) {
		lines := linesOf(f)
		if n, old := before[f]; old && len(lines) == n {
			continue // not the session of this answer
		} else if old {
			for _, x := range sinceCompact(lines[:n]) {
				knew.WriteString(said(x) + "\n")
			}
			lines = lines[n:]
		}
		for _, x := range lines {
			if bytes.Contains(x, []byte(`"tool_result"`)) {
				saw.WriteString(said(x) + "\n")
			}
		}
	}
	ans.Knew, ans.Saw = knew.String(), saw.String()
	ans.Use.Seconds = time.Since(start).Seconds()
	return ans, nil
}

func (l *lifeRun) provider() bool { return strings.HasPrefix(l.Rec.Model, "scripted:") }

// emptyBut empties a folder but for one entry.
func emptyBut(dir, keep string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	es, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range es {
		if e.Name() != keep {
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}
