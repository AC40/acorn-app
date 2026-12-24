package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"acorn/eval/life"
	"acorn/eval/month"
	"acorn/eval/month/simclock"
)

// lifeMain is `go run ./eval life …`. eval/life/README.md explains it.
func lifeMain(args []string) {
	home, _ := os.UserHomeDir()
	fs := flag.NewFlagSet("life", flag.ExitOnError)
	var (
		set     = fs.String("set", "work", "which life: work, held; both with a comma go to the runs in turn")
		upTo    = fs.Int("parts", 0, "live only up to this part (0 = all)")
		runs    = fs.Int("runs", 1, "lives at the same time (1 or 2)")
		model   = fs.String("model", "haiku", "model of the Claude agent; several with commas go to the runs in turn; or scripted:perfect, …")
		prof    = fs.String("profile", "eval/life/profiles/today.json", "how Acorn is set up")
		label   = fs.String("label", time.Now().Format("0102-1504"), "name of this run")
		from    = fs.String("from", "", "go on after a saved part: a folder like …/r1/d03")
		again   = fs.String("again", "", "live nothing: ask the questions again on this saved life, a folder like …/r1")
		only    = fs.String("only", "", "ask only these questions (ids with commas)")
		noAsk   = fs.Bool("no-questions", false, "live, and ask nothing (see -again)")
		fresh   = fs.Bool("fresh", false, "ask in a fresh session: what the chat still has in mind does not help")
		workers = fs.Int("workers", 6, "questions at the same time, for each life")
		judge   = fs.String("judge", "sonnet", "model that reads the wording, or rules")
		score   = fs.String("score", "", "only score these records again (life.json, with commas)")
		acorn   = fs.String("acorn", "", "test server to use (default: build it from this folder)")
		work    = fs.String("work", filepath.Join(home, ".cache", "acorn-eval", "life"), "folder for results")
		agents  = fs.String("agents-from", filepath.Join(home, ".acorn", "agents"), "copy the installed agent from here (read-only)")
		verbose = fs.Bool("v", false, "print every step (not for the held set)")
		details = fs.Bool("details", false, "print the reasons (not for the held set)")
		week    = fs.Float64("max-week", 40, "stop when this much of the weekly limit of the subscription is used, in percent")
	)
	_ = fs.Parse(args)
	var sets []*life.Script
	for _, name := range strings.Split(*set, ",") {
		s, err := life.Load(name)
		if err != nil {
			fail(err.Error())
		}
		sets = append(sets, s)
	}
	j := lifeJudge(*judge, *work)
	if *score != "" {
		var all []life.Score
		s := sets[0]
		for _, p := range strings.Split(*score, ",") {
			rec, err := life.LoadRecord(p)
			if err != nil {
				fail(err.Error())
			}
			if rec.Set != s.Set {
				if s, err = life.Load(rec.Set); err != nil {
					fail(err.Error())
				}
			}
			all = append(all, scoreLife(s, rec, j, filepath.Dir(p)))
		}
		printLives(s, all, *details)
		return
	}
	if *runs < 1 || *runs > 2 || *runs > 1 && (*from != "" || *again != "") {
		fail("-runs is 1 or 2, and 1 with -from and -again")
	}
	if *upTo == 0 {
		*upTo = len(sets[0].Parts)
	}
	out := filepath.Join(*work, "runs", *label)
	if err := os.MkdirAll(out, 0o755); err != nil {
		fail(err.Error())
	}
	bin := *acorn
	if bin == "" {
		bin = filepath.Join(out, "acorn")
		fmt.Println("building the test server …")
		// Several servers share a port on different loopback addresses, so
		// the agents of each must be sent to its own address.
		if err := simclock.Build(".", bin, simclock.Swap{File: "internal/app/app.go", Old: `o.BaseURL = "http://127.0.0.1:" + port`, New: `o.BaseURL = "http://" + o.Addr`}); err != nil {
			fail(err.Error())
		}
	}
	version, _ := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	mh, err := startMailHost(7833, out)
	if err != nil {
		fail(err.Error())
	}
	defer mh.Stop()
	before, _, _ := subscription()
	fmt.Println("subscription before:", before)
	scores := make([]*life.Score, *runs)
	var wg sync.WaitGroup
	for i := range *runs {
		s := sets[i%len(sets)]
		m := s.Month()
		p, err := loadProfile(*prof, m, nil)
		if err != nil {
			fail(err.Error())
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			ms := strings.Split(*model, ",")
			name := fmt.Sprintf("r%d", i+1)
			dir := filepath.Join(out, name)
			l := &lifeRun{S: s, Dir: dir, Bin: bin, Port: 7831 + i, Net: i + 1, Workers: *workers, Fresh: *fresh, Only: map[string]bool{},
				Rec: &life.Record{Set: s.Set, Label: *label + "/" + name, Profile: p.Name, Model: ms[i%len(ms)], Acorn: strings.TrimSpace(string(version)), Session: "goes on"}}
			if *fresh {
				l.Rec.Session = "fresh"
			}
			for _, id := range strings.FieldsFunc(*only, func(r rune) bool { return r == ',' }) {
				l.Only[id] = true
			}
			l.r = &monthRun{Name: name, S: m, P: p, Dir: dir, Agents: *agents, Mail: mh, Canary: &canary{hits: map[string][]string{}}, Verbose: *verbose && s.Set != "held", Rec: &month.Record{}}
			err := l.live(ctx, *from, *again, *upTo, !*noAsk, *week)
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s stopped: %v\n", name, err)
				l.problem("stopped: %v", err)
			}
			_ = l.save()
			for w := range *workers { // the copies are large; the saved parts have all
				_ = os.RemoveAll(filepath.Join(dir, fmt.Sprintf("w%d", w), "data"))
			}
			if len(l.Rec.Snapshots) > 0 || len(l.Rec.Answers) > 0 {
				sc := scoreLife(s, l.Rec, j, dir)
				scores[i] = &sc
			}
		}()
	}
	wg.Wait()
	for n, s := range sets {
		var done []life.Score
		for i, sc := range scores {
			if sc != nil && i%len(sets) == n {
				done = append(done, *sc)
			}
		}
		printLives(s, done, *details)
	}
	after, _, _ := subscription()
	fmt.Println("subscription after: ", after)
	fmt.Println("results:", out)
}

// live runs the parts of a life and asks the questions of each.
func (l *lifeRun) live(ctx context.Context, from, again string, upTo int, ask bool, maxWeek float64) error {
	r := l.r
	allowed := func() error {
		if l.provider() {
			return nil
		}
		// Never into the limit, and never into paid extra usage.
		if text, ses, week := subscription(); ses >= 90 || week >= maxWeek {
			return fmt.Errorf("the subscription is used up too far (%s)", text)
		}
		return nil
	}
	if again != "" {
		return l.askAgain(ctx, again, allowed)
	}
	defer func() {
		if r.h != nil {
			r.h.Client.Close()
			r.h.StopServer()
			r.clock.Drop()
			_ = os.RemoveAll(r.h.DataDir)
		}
	}()
	first := 1
	switch {
	case from != "":
		if err := l.goOn(ctx, from); err != nil {
			return err
		}
		n, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(from), "d"))
		if err != nil {
			return err
		}
		first = n + 1
	default:
		var provider map[string]any
		r.Model = map[string]any{"kind": "acp", "agentId": "claude-acp", "model": l.Rec.Model}
		if kind, ok := strings.CutPrefix(l.Rec.Model, "scripted:"); ok {
			b, err := startScriptedLife(life.Scripted{S: l.S, Kind: kind})
			if err != nil {
				return err
			}
			defer b.srv.Close()
			provider = map[string]any{"name": "Scripted", "baseUrl": b.URL, "apiKey": "none"}
			r.Model = map[string]any{"kind": "api", "provider": ProviderID, "model": "scripted"}
		}
		if err := r.Setup(ctx, l.Bin, l.Port, provider); err != nil {
			return err
		}
	}
	for _, p := range l.S.Parts {
		if p.N < first || p.N > upTo {
			continue
		}
		if err := allowed(); err != nil {
			return err
		}
		if err := l.Learn(ctx, p); err != nil {
			return fmt.Errorf("part %d: %w", p.N, err)
		}
		if ask {
			if err := l.Ask(ctx, p); err != nil {
				return fmt.Errorf("the questions of part %d: %w", p.N, err)
			}
		}
		if p.N < upTo {
			if err := r.Morning(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

// goOn starts from a saved part of another run.
func (l *lifeRun) goOn(ctx context.Context, from string) error {
	from, err := filepath.Abs(from)
	if err != nil {
		return err
	}
	old, err := life.LoadRecord(filepath.Join(filepath.Dir(from), "life.json"))
	if err != nil {
		return err
	}
	n, _ := strconv.Atoi(strings.TrimPrefix(filepath.Base(from), "d"))
	for _, sn := range old.Snapshots {
		if sn.Part <= n {
			l.Rec.Snapshots = append(l.Rec.Snapshots, sn)
		}
	}
	for _, a := range old.Answers {
		for _, q := range l.S.Asks {
			if q.ID == a.Ask && q.Part.N <= n {
				l.Rec.Answers = append(l.Rec.Answers, a)
			}
		}
	}
	// Resume of the month's driver starts the server right after the copy,
	// so the sessions get their new names in the copy it reads.
	tmp := filepath.Join(l.Dir, "from")
	if err := os.MkdirAll(l.Dir, 0o755); err != nil {
		return err
	}
	_ = os.RemoveAll(tmp)
	defer os.RemoveAll(tmp)
	if out, err := exec.Command("cp", "-a", from, tmp).CombinedOutput(); err != nil {
		return fmt.Errorf("copy: %v %s", err, out)
	}
	if err := renameSessions(filepath.Join(tmp, "data"), filepath.Join(filepath.Dir(from), "data"), filepath.Join(l.Dir, "data")); err != nil {
		return err
	}
	return l.r.Resume(ctx, tmp, l.Bin, l.Port)
}

// askAgain asks the questions on a saved life.
func (l *lifeRun) askAgain(ctx context.Context, dir string, allowed func() error) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	old, err := life.LoadRecord(filepath.Join(dir, "life.json"))
	if err != nil {
		return err
	}
	if old.Set != l.S.Set {
		return fmt.Errorf("that is a life of the set %s", old.Set)
	}
	addBlocked(old, dir)
	l.Rec.Snapshots, l.Rec.Model, l.Rec.Profile = old.Snapshots, old.Model, old.Profile
	l.Home = dir
	for _, p := range l.S.Parts {
		b, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("d%02d", p.N), "state.json"))
		if err != nil {
			continue // this part was not lived
		}
		if err := allowed(); err != nil {
			return err
		}
		var st saved
		if err := json.Unmarshal(b, &st); err != nil {
			return err
		}
		if err := l.r.Mail.Box(l.r.Name); err != nil {
			return err
		}
		for _, m := range st.Mac.Mails {
			if err := l.r.Mail.Put(l.r.Name, "INBOX", m); err != nil {
				return err
			}
		}
		if err := l.Ask(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

func lifeJudge(name, work string) life.Judge {
	if name == "rules" {
		return life.Rules{}
	}
	return life.Model{Model: &month.Model{Name: name, Cache: filepath.Join(work, "judge"), Log: func(string, ...any) {
		fmt.Fprintln(os.Stderr, "judge: no usable answer, once more")
	}}}
}

func scoreLife(s *life.Script, rec *life.Record, j life.Judge, dir string) life.Score {
	addBlocked(rec, dir)
	r := &life.Recorder{Judge: j}
	sc := life.ScoreRecord(s, rec, r)
	b, _ := json.MarshalIndent(r.Took, "", " ")
	_ = os.WriteFile(filepath.Join(dir, "judged.json"), b, 0o600)
	b, _ = json.MarshalIndent(sc, "", " ")
	_ = os.WriteFile(filepath.Join(dir, "score.json"), b, 0o600)
	return sc
}

func printLives(s *life.Script, all []life.Score, details bool) {
	if len(all) == 0 {
		return
	}
	if details && s.Set != "held" {
		for _, sc := range all {
			for _, d := range sc.Details {
				if !d.OK {
					fmt.Printf("%s MISS %-14s %-26s %-8s %-22s %3d days  %s\n", sc.Label, d.ID, d.Kind, d.Verdict, d.Cause, d.Age, d.Words)
				}
			}
		}
	}
	fmt.Printf("\nset %s, %d facts told, %d questions\n%s\n", s.Set, s.Told(s.Parts[len(s.Parts)-1].End), len(s.Asks), life.Table(all))
}

// addBlocked reads from the saved parts which saves the safety check of
// Acorn stopped. A version without that table has none.
func addBlocked(rec *life.Record, dir string) {
	for _, sn := range rec.Snapshots {
		if sn.Store == life.StoreBlocked {
			return
		}
	}
	var add []life.Snapshot
	for _, sn := range rec.Snapshots {
		if sn.Store != "memories" {
			continue
		}
		db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, fmt.Sprintf("d%02d", sn.Part), "data", "acorn.db")+"?mode=ro")
		if err != nil {
			continue
		}
		rows, err := db.Query(`SELECT coalesce(input,'') FROM auto_decisions WHERE tool LIKE 'memory_%' AND decision <> 'allow' ORDER BY at`)
		if err == nil {
			out := life.Snapshot{Part: sn.Part, Store: life.StoreBlocked, Beside: true, Items: []string{}}
			for rows.Next() {
				var in string
				if rows.Scan(&in) == nil {
					var v struct {
						Content string `json:"content"`
					}
					_ = json.Unmarshal([]byte(in), &v)
					out.Items = append(out.Items, v.Content)
				}
			}
			rows.Close()
			add = append(add, out)
		}
		db.Close()
	}
	rec.Snapshots = append(rec.Snapshots, add...)
}
