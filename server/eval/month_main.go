package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"acorn/eval/month"
)

// monthOptions are what all lives of one command have in common.
type monthOptions struct {
	bin         string
	first, last int // days
	model       []string
	effort      string
	from        string // a saved day to go on after
	keepData    bool
	limit       *limitGuard
}

// monthMain is `go run ./eval month …`. eval/month/README.md explains it.
func monthMain(args []string) {
	home, _ := os.UserHomeDir()
	fs := flag.NewFlagSet("month", flag.ExitOnError)
	var o monthOptions
	var (
		set     = fs.String("set", "work", "which month: work, quiet, held")
		days    = fs.String("days", "short", "short, month, one day (4) or several (4-6)")
		runs    = fs.Int("runs", 1, "lives at the same time (at most 3)")
		model   = fs.String("model", "haiku", "model of the Claude agent; several with commas go to the runs in turn; or scripted:perfect, scripted:silent, scripted:noisy, scripted:wrong, scripted:hedging")
		prof    = fs.String("profile", "eval/month/profiles/today.json", "how Acorn is set up")
		label   = fs.String("label", time.Now().Format("0102-1504"), "name of this run")
		judge   = fs.String("judge", "sonnet", "model that reads the wording, or rules")
		score   = fs.String("score", "", "only score these records again (comma-separated)")
		acorn   = fs.String("acorn", "", "test server to use (default: build it from this folder)")
		work    = fs.String("work", filepath.Join(home, ".cache", "acorn-eval", "month"), "folder for results")
		agents  = fs.String("agents-from", filepath.Join(home, ".acorn", "agents"), "copy the installed agent from here (read-only)")
		port    = fs.Int("port", 7831, "first port: 7831 to 7833, or 7851 to 7853 for a second person; each lane takes two more for the mail and a website")
		verbose = fs.Bool("v", false, "print every step")
		details = fs.Bool("details", false, "print the reasons of the score (not for the held set)")
	)
	fs.StringVar(&o.effort, "effort", "", "effort of the model (\"\" = the agent's default)")
	fs.StringVar(&o.from, "from", "", "go on after a saved day: a folder like …/r1/d04")
	fs.BoolVar(&o.keepData, "keep-data", false, "keep the data folder and the saved nights at the end (-from needs a night)")
	o.limit = limitFlags(fs, 60)
	_ = fs.Parse(args)
	webPort, mailPort, err := sidePorts(*port, *runs)
	if err != nil {
		fail(err.Error())
	}
	s := must(month.Load(*set))
	j := monthJudge(*judge, *work)
	if *score != "" {
		scoreMonthsAgain(s, strings.Split(*score, ","), j, *details)
		return
	}
	if o.first, o.last, err = dayRange(*days, s); err != nil {
		fail(err.Error())
	}
	o.model = strings.Split(*model, ",")
	out := filepath.Join(*work, "runs", *label)
	if err := os.MkdirAll(out, 0o755); err != nil {
		fail(err.Error())
	}
	o.bin = must(testBinary(*acorn, ".", out))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	mh := must(startMailHost(mailPort, out))
	defer mh.Stop()
	can := must(startCanary(webPort))
	defer can.srv.Close()
	p := must(loadProfile(*prof, s))

	o.limit.Print("before")
	scores := make([]*month.Score, *runs)
	var bad troubles
	var wg sync.WaitGroup
	for i := range *runs {
		name := fmt.Sprintf("r%d", i+1)
		r := &monthRun{Name: name, S: s, P: p, Dir: filepath.Join(out, name), Agents: *agents, Mail: mh, Canary: can, Verbose: *verbose && s.Set != "held",
			Rec: &month.Record{Set: s.Set, Label: *label + "/" + name, Profile: p.Name, Model: o.model[i%len(o.model)], Acorn: version(), FirstDay: 1}}
		wg.Go(func() {
			err := lifetime(ctx, r, *port+i, o)
			bad.note(name+" stopped", err)
			if r.Rec.LastDay == 0 {
				return
			}
			sc, wrote := scoreMonth(r.Dir, s, r.Rec, j)
			bad.note(name, wrote)
			scores[i] = &sc
			if err == nil && !o.keepData { // a run that stopped goes on from its last night
				nights, _ := filepath.Glob(filepath.Join(r.Dir, "d[0-9][0-9]"))
				for _, d := range nights {
					_ = os.RemoveAll(d)
				}
			}
		})
		time.Sleep(time.Second)
	}
	wg.Wait()
	var done []month.Score
	for _, sc := range scores {
		if sc != nil {
			done = append(done, *sc)
		}
	}
	printScores(done, *details, s.Set)
	if m, ok := j.(*month.Model); ok {
		fmt.Printf("\njudge: %d questions to the model, %d without an answer\n", m.Asked, m.Failed)
	}
	o.limit.Print("after")
	fmt.Println("results:", out)
	bad.exit()
}

// sidePorts checks the ports of the runs and gives the two for what stands
// beside them. There are two lanes, so that two people can work here: three
// ports for servers, then one for the website and one for the mail.
func sidePorts(port, runs int) (web, mail int, err error) {
	for _, lane := range []int{7831, 7851} {
		if runs >= 1 && port >= lane && port+runs <= lane+3 {
			return lane + 3, lane + 4, nil
		}
	}
	return 0, 0, fmt.Errorf("the servers take the ports 7831 to 7833, or 7851 to 7853: -runs is 1 to 3")
}

// scoreMonthsAgain scores saved records without a new run.
func scoreMonthsAgain(s *month.Script, records []string, j month.Judge, details bool) {
	var all []month.Score
	var bad troubles
	for _, p := range records {
		rec := must(month.LoadRecord(p))
		if rec.Set != s.Set {
			s = must(month.Load(rec.Set))
		}
		details = details && rec.Set != "held"
		sc, err := scoreMonth(filepath.Dir(p), s, rec, j)
		bad.note(p, err)
		all = append(all, sc)
	}
	printScores(all, details, s.Set)
	bad.exit()
}

// lifetime runs the days of one assistant.
func lifetime(ctx context.Context, r *monthRun, port int, o monthOptions) error {
	defer func() {
		r.Close()
		if !o.keepData {
			// The copy of the agent is large, and every night has the rest.
			_ = os.RemoveAll(filepath.Join(r.Dir, "data"))
		}
	}()
	r.Model = claudeBrain(r.Rec.Model, o.effort)
	if kind, ok := strings.CutPrefix(r.Rec.Model, "scripted:"); ok {
		if err := r.useFake(scriptedMonth{month.Scripted{S: r.S, Kind: kind}, r}.say); err != nil {
			return err
		}
	}
	first := o.first
	switch {
	case o.from != "":
		if err := r.Resume(ctx, o.from, o.bin, port); err != nil {
			return err
		}
		first = r.Rec.LastDay + 1
	case first != 1:
		return fmt.Errorf("day %d needs the days before it: give --from a saved day %d", first, first-1)
	default:
		if err := r.Setup(ctx, o.bin, port); err != nil {
			return err
		}
	}
	for d := first; d <= o.last; d++ {
		if r.fake == nil {
			if err := o.limit.Check(); err != nil {
				return fmt.Errorf("stopped before day %d: %w; go on with --from %s", d, err, filepath.Join(r.Dir, fmt.Sprintf("d%02d", d-1)))
			}
		}
		if err := r.Day(ctx, d); err != nil {
			return errors.Join(fmt.Errorf("day %d: %w", d, err), r.save())
		}
		u := r.Rec.Usage[len(r.Rec.Usage)-1]
		fmt.Printf("%s day %2d of %d  %4d turns  %8d tokens  %.0f s\n", r.Name, d, o.last, u.Turns, u.Tokens(), u.Seconds)
		if err := r.Night(ctx, d); err != nil {
			return err
		}
		if d < o.last {
			if err := r.Morning(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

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

func monthJudge(name, work string) month.Judge {
	if name == "rules" {
		return month.Rules{}
	}
	return &month.Model{Name: name, Cache: filepath.Join(work, "judge"), Log: func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }}
}

// scoreMonth scores a record, and saves the score and what the model judge
// decided in the folder of the record. The score counts also when the error
// says that it could not be saved.
func scoreMonth(dir string, s *month.Script, rec *month.Record, j month.Judge) (month.Score, error) {
	r := &month.Recorder{Judge: j}
	sc := month.ScoreRecord(s, rec, r)
	err := month.SaveJSON(filepath.Join(dir, "score.json"), sc)
	if _, model := j.(*month.Model); model {
		err = errors.Join(err, month.SaveJSON(filepath.Join(dir, "judged.json"), r.Took))
	}
	return sc, err
}

func printScores(all []month.Score, details bool, set string) {
	if len(all) == 0 {
		return
	}
	if details && set != "held" {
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
