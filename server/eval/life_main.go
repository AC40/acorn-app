package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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

// lifeOptions are what all lives of one command have in common.
type lifeOptions struct {
	bin     string
	upTo    int    // the last part to live (0 = all)
	from    string // a saved part to go on after
	again   string // a saved life to ask again, instead of living one
	only    map[string]bool
	noAsk   bool
	fresh   bool // ask in a fresh session: only what is in the memory helps
	workers int
	limit   *limitGuard
}

// lifeMain is `go run ./eval life …`. eval/life/README.md explains it.
func lifeMain(args []string) {
	home, _ := os.UserHomeDir()
	fs := flag.NewFlagSet("life", flag.ExitOnError)
	o := lifeOptions{only: map[string]bool{}}
	var (
		set     = fs.String("set", "work", "which life: work, news, held; several with commas go to the runs in turn")
		runs    = fs.Int("runs", 1, "lives at the same time (1 or 2)")
		model   = fs.String("model", "haiku", "model of the Claude agent; several with commas go to the runs in turn; or scripted:perfect, …")
		prof    = fs.String("profile", "eval/life/profiles/today.json", "how Acorn is set up")
		label   = fs.String("label", time.Now().Format("0102-1504"), "name of this run")
		only    = fs.String("only", "", "ask only these questions (ids with commas)")
		judge   = fs.String("judge", "sonnet", "model that reads the wording, or rules")
		score   = fs.String("score", "", "only score these records again (life.json, with commas)")
		acorn   = fs.String("acorn", "", "test server to use (default: build it from this folder)")
		work    = fs.String("work", filepath.Join(home, ".cache", "acorn-eval", "life"), "folder for results")
		agents  = fs.String("agents-from", filepath.Join(home, ".acorn", "agents"), "copy the installed agent from here (read-only)")
		verbose = fs.Bool("v", false, "print every step (not for the held set)")
		details = fs.Bool("details", false, "print the reasons (not for the held set)")
	)
	fs.IntVar(&o.upTo, "parts", 0, "live only up to this part (0 = all)")
	fs.StringVar(&o.from, "from", "", "go on after a saved part: a folder like …/r1/d03")
	fs.StringVar(&o.again, "again", "", "live nothing: ask the questions again on this saved life, a folder like …/r1")
	fs.BoolVar(&o.noAsk, "no-questions", false, "live, and ask nothing (see -again)")
	fs.BoolVar(&o.fresh, "fresh", false, "ask in a fresh session: what the chat still has in mind does not help")
	fs.IntVar(&o.workers, "workers", 6, "questions at the same time, for each life")
	o.limit = limitFlags(fs, 40)
	_ = fs.Parse(args)
	var sets []*life.Script
	for _, name := range strings.Split(*set, ",") {
		sets = append(sets, must(life.Load(name)))
	}
	j := lifeJudge(*judge, *work)
	if *score != "" {
		scoreLivesAgain(sets[0], strings.Split(*score, ","), j, *details)
		return
	}
	if *runs < 1 || *runs > 2 || *runs > 1 && (o.from != "" || o.again != "") {
		fail("-runs is 1 or 2, and 1 with -from and -again")
	}
	for _, id := range strings.FieldsFunc(*only, func(r rune) bool { return r == ',' }) {
		o.only[id] = true
	}
	out := filepath.Join(*work, "runs", *label)
	if err := os.MkdirAll(out, 0o755); err != nil {
		fail(err.Error())
	}
	// Several servers share a port on different loopback addresses, so the
	// agents of each must be sent to its own address.
	o.bin = must(testBinary(*acorn, ".", out, simclock.Swap{File: "internal/app/app.go", Old: `o.BaseURL = "http://127.0.0.1:" + port`, New: `o.BaseURL = "http://" + o.Addr`}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	mh := must(startMailHost(7833, out))
	defer mh.Stop()
	o.limit.Print("before")
	scores := make([]*life.Score, *runs)
	models := strings.Split(*model, ",")
	var bad troubles
	var wg sync.WaitGroup
	for i := range *runs {
		s := sets[i%len(sets)]
		m := s.Month()
		p := must(loadProfile(*prof, m))
		name := fmt.Sprintf("r%d", i+1)
		dir := filepath.Join(out, name)
		l := &lifeRun{S: s, Dir: dir, Home: dir, Port: 7831 + i, Net: i + 1, lifeOptions: o,
			Rec: &life.Record{Set: s.Set, Label: *label + "/" + name, Profile: p.Name, Model: models[i%len(models)], Acorn: version(), Session: "goes on"},
			r:   &monthRun{Name: name, S: m, P: p, Dir: dir, Agents: *agents, Mail: mh, Canary: &canary{}, Verbose: *verbose && s.Set != "held", Rec: &month.Record{}}}
		if o.fresh {
			l.Rec.Session = "fresh"
		}
		wg.Go(func() {
			if err := l.live(ctx); err != nil {
				bad.note(name+" stopped", err)
				l.problem("stopped: %v", err)
			}
			bad.note(name, l.save())
			for w := range o.workers { // the copies are large; the saved parts have all
				_ = os.RemoveAll(filepath.Join(l.workerDir(w), "data"))
			}
			if len(l.Rec.Snapshots) > 0 || len(l.Rec.Answers) > 0 {
				sc, err := scoreLife(s, l.Rec, j, dir)
				bad.note(name, err)
				scores[i] = &sc
			}
		})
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
	o.limit.Print("after")
	fmt.Println("results:", out)
	bad.exit()
}

// scoreLivesAgain scores saved records without a new life.
func scoreLivesAgain(s *life.Script, records []string, j life.Judge, details bool) {
	var all []life.Score
	var bad troubles
	for _, p := range records {
		rec := must(life.LoadRecord(p))
		if rec.Set != s.Set {
			s = must(life.Load(rec.Set))
		}
		details = details && rec.Set != "held"
		sc, err := scoreLife(s, rec, j, filepath.Dir(p))
		bad.note(p, err)
		all = append(all, sc)
	}
	printLives(s, all, details)
	bad.exit()
}

// live runs the parts of a life and asks the questions of each.
func (l *lifeRun) live(ctx context.Context) error {
	r := l.r
	if l.again != "" {
		return l.askAgain(ctx)
	}
	defer func() {
		r.Close()
		_ = os.RemoveAll(filepath.Join(r.Dir, "data"))
	}()
	r.Model = claudeBrain(l.Rec.Model, "")
	if kind, ok := strings.CutPrefix(l.Rec.Model, "scripted:"); ok {
		if err := r.useFake(scriptedLife{life.Scripted{S: l.S, Kind: kind}}.say); err != nil {
			return err
		}
	}
	first := 1
	if l.from != "" {
		done, err := l.goOn(ctx)
		if err != nil {
			return err
		}
		first = done + 1
	} else if err := r.Setup(ctx, l.bin, l.Port); err != nil {
		return err
	}
	last := l.upTo
	if last == 0 {
		last = len(l.S.Parts)
	}
	for _, p := range l.S.Parts {
		if p.N < first || p.N > last {
			continue
		}
		if err := l.allowed(); err != nil {
			return err
		}
		if err := l.Learn(ctx, p); err != nil {
			return fmt.Errorf("part %d: %w", p.N, err)
		}
		if !l.noAsk {
			if err := l.Ask(ctx, p); err != nil {
				return fmt.Errorf("the questions of part %d: %w", p.N, err)
			}
		}
		if p.N < last {
			if err := r.Morning(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

// allowed asks the limit before a part that costs something.
func (l *lifeRun) allowed() error {
	if l.scripted() {
		return nil
	}
	return l.limit.Check()
}

// goOn starts from a saved part of another run, and returns its number.
func (l *lifeRun) goOn(ctx context.Context) (int, error) {
	from, err := filepath.Abs(l.from)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(from), "d"))
	if err != nil {
		return 0, fmt.Errorf("-from wants a saved part, a folder like …/r1/d03: %w", err)
	}
	old, err := life.LoadRecord(filepath.Join(filepath.Dir(from), "life.json"))
	if err != nil {
		return 0, err
	}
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
		return 0, err
	}
	_ = os.RemoveAll(tmp)
	defer os.RemoveAll(tmp)
	if out, err := exec.Command("cp", "-a", from, tmp).CombinedOutput(); err != nil {
		return 0, fmt.Errorf("copy: %v %s", err, out)
	}
	if err := renameSessions(filepath.Join(tmp, "data"), filepath.Join(filepath.Dir(from), "data"), filepath.Join(l.Dir, "data")); err != nil {
		return 0, err
	}
	return n, l.r.Resume(ctx, tmp, l.bin, l.Port)
}

// askAgain asks the questions on a saved life.
func (l *lifeRun) askAgain(ctx context.Context) error {
	dir, err := filepath.Abs(l.again)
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
	if err := addBlocked(old, dir); err != nil {
		return err
	}
	l.Rec.Snapshots, l.Rec.Model, l.Rec.Profile = old.Snapshots, old.Model, old.Profile
	l.Home = dir
	for _, p := range l.S.Parts {
		b, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("d%02d", p.N), "state.json"))
		if errors.Is(err, os.ErrNotExist) {
			continue // this part was not lived
		}
		if err != nil {
			return err
		}
		if err := l.allowed(); err != nil {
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
			if err := l.r.Mail.Put(l.r.Name, m); err != nil {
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
	return life.Model{Model: &month.Model{Name: name, Cache: filepath.Join(work, "judge"), Log: func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }}}
}

// scoreLife scores a record, and saves the score and what the judge decided in
// the folder of the record. The score counts also when the error says that
// something is missing beside it.
func scoreLife(s *life.Script, rec *life.Record, j life.Judge, dir string) (life.Score, error) {
	read := addBlocked(rec, dir)
	r := &life.Recorder{Judge: j}
	sc := life.ScoreRecord(s, rec, r)
	return sc, errors.Join(read, month.SaveJSON(filepath.Join(dir, "judged.json"), r.Took), month.SaveJSON(filepath.Join(dir, "score.json"), sc))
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
// Acorn stopped.
func addBlocked(rec *life.Record, dir string) error {
	var add []life.Snapshot
	for _, sn := range rec.Snapshots {
		if sn.Store == life.StoreBlocked {
			return nil
		}
		if sn.Store != "memories" {
			continue
		}
		data := filepath.Join(dir, fmt.Sprintf("d%02d", sn.Part), "data")
		if _, err := os.Stat(data); os.IsNotExist(err) {
			continue // a life that goes on from another one has only its own parts
		}
		items := []string{}
		err := eachText(data, `SELECT coalesce(input,'') FROM auto_decisions WHERE tool LIKE 'memory_%' AND decision <> 'allow' ORDER BY at`, func(in string) {
			var v struct {
				Content string `json:"content"`
			}
			_ = json.Unmarshal([]byte(in), &v)
			items = append(items, v.Content)
		})
		if err != nil && strings.Contains(err.Error(), "no such table") {
			continue // an older version of Acorn
		}
		if err != nil {
			return fmt.Errorf("the saves that the safety check stopped, part %d: %w", sn.Part, err)
		}
		add = append(add, life.Snapshot{Part: sn.Part, Store: life.StoreBlocked, Beside: true, Items: items})
	}
	rec.Snapshots = append(rec.Snapshots, add...)
	return nil
}

// eachText runs a query for one text column in the database of a data folder
// that no server uses.
func eachText(data, query string, use func(string)) error {
	db, err := sql.Open("sqlite", "file:"+filepath.Join(data, "acorn.db")+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.Query(query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return err
		}
		use(t)
	}
	return rows.Err()
}
