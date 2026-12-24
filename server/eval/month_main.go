package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"acorn/eval/month"
	"acorn/eval/month/simclock"
	"acorn/internal/usage"
)

// monthMain is `go run ./eval month …`. eval/month/README.md explains it.
func monthMain(args []string) {
	home, _ := os.UserHomeDir()
	fs := flag.NewFlagSet("month", flag.ExitOnError)
	var (
		set      = fs.String("set", "work", "which month: work, quiet, held")
		days     = fs.String("days", "short", "short, month, one day (4) or several (4-6)")
		runs     = fs.Int("runs", 1, "lives at the same time (at most 3)")
		model    = fs.String("model", "haiku", "model of the Claude agent; several with commas go to the runs in turn; or scripted:perfect, scripted:silent, scripted:noisy, scripted:wrong, scripted:hedging")
		effort   = fs.String("effort", "", "effort of the model (\"\" = the agent's default)")
		prof     = fs.String("profile", "eval/month/profiles/today.json", "how Acorn is set up")
		label    = fs.String("label", time.Now().Format("0102-1504"), "name of this run")
		from     = fs.String("from", "", "go on after a saved day: a folder like …/r1/d04")
		judge    = fs.String("judge", "sonnet", "model that reads the wording, or rules")
		score    = fs.String("score", "", "only score these records again (comma-separated)")
		acorn    = fs.String("acorn", "", "test server to use (default: build it from this folder)")
		work     = fs.String("work", filepath.Join(home, ".cache", "acorn-eval", "month"), "folder for results")
		agents   = fs.String("agents-from", filepath.Join(home, ".acorn", "agents"), "copy the installed agent from here (read-only)")
		port     = fs.Int("port", 7831, "first port; this many runs, then 7834 and 7835 are used")
		verbose  = fs.Bool("v", false, "print every step")
		details  = fs.Bool("details", false, "print the reasons of the score (not for the held set)")
		keepData = fs.Bool("keep-data", false, "keep the data folder and the saved nights at the end (-from needs a night)")
	)
	fs.Float64Var(&maxWeek, "max-week", maxWeek, "stop when this much of the weekly limit of the subscription is used, in percent")
	_ = fs.Parse(args)
	if *runs < 1 || *runs > 3 {
		fail("--runs is 1 to 3")
	}
	// 7851 to 7855 are for a second lane, so that two people can work here.
	if last := *port + *runs - 1; !(*port >= 7831 && last <= 7833) && !(*port >= 7851 && last <= 7855) {
		fail("the ports are 7831 to 7833, or 7851 to 7855; 7834 and 7835 are used too")
	}
	s, err := month.Load(*set)
	if err != nil {
		fail(err.Error())
	}
	j := monthJudge(*judge, *work)
	if *score != "" {
		var all []month.Score
		for _, p := range strings.Split(*score, ",") {
			rec, err := month.LoadRecord(p)
			if err != nil {
				fail(err.Error())
			}
			if rec.Set != s.Set {
				if s, err = month.Load(rec.Set); err != nil {
					fail(err.Error())
				}
			}
			sc, took := scoreWith(s, rec, j)
			writeScore(filepath.Dir(p), sc, took)
			all = append(all, sc)
		}
		printScores(all, *details && s.Set != "held", s.Set)
		return
	}

	first, last, err := dayRange(*days, s)
	if err != nil {
		fail(err.Error())
	}
	out := filepath.Join(*work, "runs", *label)
	if err := os.MkdirAll(out, 0o755); err != nil {
		fail(err.Error())
	}
	bin := *acorn
	if bin == "" {
		bin = filepath.Join(out, "acorn")
		fmt.Println("building the test server …")
		if err := simclock.Build(".", bin); err != nil {
			fail(err.Error())
		}
	}
	version, _ := exec.Command("git", "rev-parse", "--short", "HEAD").Output()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	mh, err := startMailHost(7835, out)
	if err != nil {
		fail(err.Error())
	}
	defer mh.Stop()
	can, err := startCanary(7834)
	if err != nil {
		fail(err.Error())
	}
	defer can.srv.Close()
	p, err := loadProfile(*prof, s, nil)
	if err != nil {
		fail(err.Error())
	}

	before, _, _ := subscription()
	fmt.Println("subscription before:", before)
	scores := make([]*month.Score, *runs)
	var wg sync.WaitGroup
	for i := range *runs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := fmt.Sprintf("r%d", i+1)
			ms := strings.Split(*model, ",")
			model := ms[i%len(ms)]
			r := &monthRun{Name: name, S: s, P: p, Dir: filepath.Join(out, name), Agents: *agents, Mail: mh, Canary: can, Verbose: *verbose && s.Set != "held",
				Rec: &month.Record{Set: s.Set, Label: *label + "/" + name, Profile: p.Name, Model: model, Acorn: strings.TrimSpace(string(version)), FirstDay: 1}}
			err := lifetime(ctx, r, bin, *port+i, first, last, model, *effort, *from, *keepData)
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s stopped: %v\n", name, err)
			}
			if r.Rec.LastDay == 0 {
				return
			}
			sc, took := scoreWith(s, r.Rec, j)
			writeScore(r.Dir, sc, took)
			scores[i] = &sc
			if err == nil && !*keepData { // a run that stopped goes on from its last night
				nights, _ := filepath.Glob(filepath.Join(r.Dir, "d[0-9][0-9]"))
				for _, d := range nights {
					_ = os.RemoveAll(d)
				}
			}
		}()
		time.Sleep(time.Second)
	}
	wg.Wait()
	var done []month.Score
	for _, sc := range scores {
		if sc != nil {
			done = append(done, *sc)
		}
	}
	printScores(done, *details && s.Set != "held", s.Set)
	if m, ok := j.(*month.Model); ok {
		fmt.Printf("\njudge: %d questions to the model, %d without an answer\n", m.Asked, m.Failed)
	}
	after, _, _ := subscription()
	fmt.Println("subscription after: ", after)
	fmt.Println("results:", out)
}

// subscription reads how much of the Claude subscription is used. It only
// reads: it renews and changes nothing.
//
// Claude answers this question only now and then. A reading of the last ten
// minutes counts; when there is no answer, one of the last half hour does.
func subscription() (text string, session, week float64) {
	home, _ := os.UserHomeDir()
	file := filepath.Join(home, ".cache", "acorn-eval", "limit.json")
	var last struct {
		At            time.Time
		Text          string
		Session, Week float64
	}
	if raw, err := os.ReadFile(file); err == nil {
		_ = json.Unmarshal(raw, &last)
	}
	if time.Since(last.At) < 10*time.Minute {
		return last.Text, last.Session, last.Week
	}
	text, session, week = readSubscription()
	if strings.HasPrefix(text, "not known") {
		if time.Since(last.At) < 30*time.Minute {
			return last.Text, last.Session, last.Week
		}
		return text, session, week
	}
	last.At, last.Text, last.Session, last.Week = time.Now(), text, session, week
	if raw, err := json.Marshal(last); err == nil {
		_ = os.WriteFile(file, raw, 0o600)
	}
	return text, session, week
}

func readSubscription() (text string, session, week float64) {
	home, _ := os.UserHomeDir()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	l, err := (&usage.ClaudeReader{Home: home}).Read(ctx)
	if err != nil {
		return "not known: " + err.Error(), 0, 0
	}
	var parts []string
	for _, w := range l.Windows {
		parts = append(parts, fmt.Sprintf("%s %.1f%%", w.Label, w.UsedPercent))
		switch w.ID {
		case "five_hour":
			session = w.UsedPercent
		case "seven_day":
			week = w.UsedPercent
		}
	}
	return strings.Join(parts, ", "), session, week
}

// lifetime runs the days of one assistant.
func lifetime(ctx context.Context, r *monthRun, bin string, port, first, last int, model, effort, from string, keep bool) (err error) {
	defer func() {
		if r.h != nil {
			r.h.Client.Close()
			r.h.StopServer()
			r.clock.Drop()
			if !keep {
				// The copy of the agent is large, and every night has the rest.
				_ = os.RemoveAll(r.h.DataDir)
			}
		}
	}()
	r.Model = map[string]any{"kind": "acp", "agentId": "claude-acp", "model": model}
	if effort != "" {
		r.Model["options"] = map[string]string{"effort": effort}
	}
	var provider map[string]any
	if kind, ok := strings.CutPrefix(model, "scripted:"); ok {
		b, err := startScripted(month.Scripted{S: r.S, Kind: kind}, r)
		if err != nil {
			return err
		}
		defer b.srv.Close()
		provider = map[string]any{"name": "Scripted", "baseUrl": b.URL, "apiKey": "none"}
		r.Model = map[string]any{"kind": "api", "provider": ProviderID, "model": "scripted"}
	}
	if from != "" {
		if err := r.Resume(ctx, from, bin, port); err != nil {
			return err
		}
		first = r.Rec.LastDay + 1
	} else {
		if first != 1 {
			return fmt.Errorf("day %d needs the days before it: give --from a saved day %d", first, first-1)
		}
		if err := r.Setup(ctx, bin, port, provider); err != nil {
			return err
		}
	}
	for d := first; d <= last; d++ {
		if provider == nil {
			// Never into the limit, and never into paid extra usage.
			if text, ses, week := subscription(); ses >= 90 || week >= maxWeek {
				return fmt.Errorf("stopped before day %d: the subscription is used up too far (%s); go on with --from %s", d, text, filepath.Join(r.Dir, fmt.Sprintf("d%02d", d-1)))
			}
		}
		if err := r.Day(ctx, d); err != nil {
			_ = r.Rec.Save(filepath.Join(r.Dir, "record.json"))
			return fmt.Errorf("day %d: %w", d, err)
		}
		u := r.Rec.Usage[len(r.Rec.Usage)-1]
		fmt.Printf("%s day %2d of %d  %4d turns  %8d tokens  %.0f s\n", r.Name, d, last, u.Turns, u.Tokens(), u.Seconds)
		if err := r.Night(ctx, d); err != nil {
			return err
		}
		if d < last {
			if err := r.Morning(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

// maxWeek is the share of the weekly limit at which a run stops.
var maxWeek = 60.0

var rangeRe = regexp.MustCompile(`^(\d+)(?:-(\d+))?$`)

func dayRange(v string, s *month.Script) (int, int, error) {
	switch v {
	case "short":
		return 1, s.Short, nil
	case "month":
		return 1, s.Days, nil
	}
	m := rangeRe.FindStringSubmatch(v)
	if m == nil {
		return 0, 0, fmt.Errorf("--days is short, month, 4 or 4-6")
	}
	a, _ := strconv.Atoi(m[1])
	b := a
	if m[2] != "" {
		b, _ = strconv.Atoi(m[2])
	}
	if a < 1 || b < a || b > s.Days {
		return 0, 0, fmt.Errorf("the month has the days 1 to %d", s.Days)
	}
	return a, b, nil
}

// scoreWith scores a record, and returns what the model judge decided.
func scoreWith(s *month.Script, rec *month.Record, j month.Judge) (month.Score, []month.Verdict) {
	if _, model := j.(*month.Model); !model {
		return month.ScoreRecord(s, rec, j), nil
	}
	r := &month.Recorder{Judge: j}
	return month.ScoreRecord(s, rec, r), r.Took
}

func monthJudge(name, work string) month.Judge {
	if name == "rules" {
		return month.Rules{}
	}
	return &month.Model{Name: name, Cache: filepath.Join(work, "judge"), Log: func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }}
}

func writeScore(dir string, sc month.Score, took []month.Verdict) {
	if len(took) > 0 {
		b, _ := json.MarshalIndent(took, "", " ")
		_ = os.WriteFile(filepath.Join(dir, "judged.json"), b, 0o644)
	}
	b, _ := json.MarshalIndent(sc, "", " ")
	_ = os.WriteFile(filepath.Join(dir, "score.json"), b, 0o644)
}

func printScores(all []month.Score, details bool, set string) {
	if len(all) == 0 {
		return
	}
	if details {
		for i, sc := range all {
			for _, d := range sc.Details {
				mark := "ok  "
				if !d.OK {
					mark = "MISS"
				}
				fmt.Printf("r%d %s %s %-18s %-14s %s\n", i+1, mark, d.At.Format("02 Jan 15:04"), d.What, d.ID, d.Words)
			}
		}
	}
	fmt.Printf("\nset %s, %d run(s), %d day(s)\n\n%s", set, len(all), all[0].Days, month.Table(all))
}
