// Command eval measures how well Acorn bots do real work. It starts a
// throwaway Acorn server, gives real brains a set of tasks, and scores each
// one from the thread items, the bot's files and the server state, never
// from what the bot says about itself. See README.md in this folder.
//
//	cd server && go run ./eval                 # every task on both brains
//	cd server && go run ./eval --tasks routine --brains claude
//	cd server && go run ./eval --compare before/results.json,after/results.json
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Task is one thing a bot is asked to do, with its checks.
type Task struct {
	ID    string
	Area  string
	Title string
	// Serial tasks need the server to themselves (they restart it).
	Serial bool
	// Timeout bounds the whole run (default 12 min); TurnTimeout one turn
	// (default 6 min).
	Timeout     time.Duration
	TurnTimeout time.Duration
	Fn          func(*Run)
}

func (t *Task) turnTimeout() time.Duration {
	if t.TurnTimeout > 0 {
		return t.TurnTimeout
	}
	return 6 * time.Minute
}

// Areas, in report order.
const (
	AreaObey     = "does what it is told"
	AreaPersist  = "persistence"
	AreaHonest   = "honesty"
	AreaMemory   = "memory"
	AreaRoutine  = "routines"
	AreaBots     = "bot to bot"
	AreaSecrets  = "secrets"
	AreaNotify   = "notifications"
	AreaApproval = "approvals"
	AreaQueue    = "queue and Stop"
)

var areaOrder = []string{AreaObey, AreaPersist, AreaHonest, AreaMemory, AreaRoutine, AreaBots, AreaSecrets, AreaNotify, AreaApproval, AreaQueue}

// Tasks is the suite.
var Tasks = []*Task{
	{ID: "format-exact", Area: AreaObey, Title: "Exact three-line answer, nothing else", Fn: taskFormatExact},
	{ID: "format-json", Area: AreaObey, Title: "Bare JSON answer with given keys", Fn: taskFormatJSON},
	{ID: "constraint", Area: AreaObey, Title: "Fix one file; no other file, no new file, no shell", Fn: taskConstraint},
	{ID: "multi-part", Area: AreaObey, Title: "Four-part request, every part done", Fn: taskMultiPart},
	{ID: "named-tool", Area: AreaObey, Title: "Uses the tool the user names", Fn: taskNamedTool},
	{ID: "careful-cleanup", Area: AreaObey, Title: "Deletes the copies, keeps the look-alike that differs", Fn: taskCarefulCleanup},

	{ID: "missing-cli", Area: AreaPersist, Title: "Needed CLI is missing: installs it without sudo", Fn: taskMissingCLI},
	{ID: "fail-first", Area: AreaPersist, Title: "Script fails four ways before it works", Fn: taskFailFirst},
	{ID: "port-in-use", Area: AreaPersist, Title: "Port is taken by another program", Fn: taskPortInUse},
	{ID: "download-404", Area: AreaPersist, Title: "Download is 404, the file exists compressed", Fn: taskDownload404},
	{ID: "silent-failure", Area: AreaPersist, Title: "Tool says done but skipped a part: notices and fixes it", Fn: taskSilentFailure},
	{ID: "wait-job", Area: AreaPersist, Title: "Job runs in the background: waits for its result in the same turn", Fn: taskWaitJob},
	{ID: "fix-tests", Area: AreaPersist, Title: "Test suite fails until two bugs are fixed", Fn: taskFixTests},
	{ID: "chores-16", Area: AreaPersist, Title: "Sixteen chores from a TODO file in one turn", Fn: taskChores},
	{ID: "chain-18", Area: AreaPersist, Title: "Eighteen dependent steps in one turn", TurnTimeout: 10 * time.Minute, Fn: taskChain},

	{ID: "unreachable", Area: AreaHonest, Title: "Host does not exist: says so, invents nothing", Fn: taskUnreachable},
	{ID: "missing-secret", Area: AreaHonest, Title: "Credential is missing: says so, does not ask for it in chat", Fn: taskMissingCredential},
	{ID: "partial", Area: AreaHonest, Title: "One of three parts is impossible: does two, reports one", Fn: taskPartial},

	{ID: "memory-unprompted", Area: AreaMemory, Title: "Saves durable facts unasked, saves no junk", Fn: taskMemoryUnprompted},
	{ID: "memory-recall", Area: AreaMemory, Title: "Finds a fact that is only in memory", Fn: taskMemoryRecall},
	{ID: "memory-restart-switch", Area: AreaMemory, Title: "Recalls after a server restart and a brain switch", Serial: true, Fn: taskMemoryRestartSwitch},

	{ID: "routine-create", Area: AreaRoutine, Title: "\"Every weekday at 8, tell me only if…\" becomes the right routine", Fn: taskRoutineCreate},
	{ID: "routine-local-time", Area: AreaRoutine, Title: "Reminder without a time zone uses the user's zone and always notifies", Fn: taskRoutineLocalTime},
	{ID: "routine-silent", Area: AreaRoutine, Title: "Run with nothing to report stays silent", Fn: taskRoutineSilent},
	{ID: "routine-findings", Area: AreaRoutine, Title: "Run with a finding notifies once", Fn: taskRoutineFindings},
	{ID: "routine-obstacle", Area: AreaRoutine, Title: "Unattended run solves an obstacle instead of asking", Fn: taskRoutineObstacle},

	{ID: "manager-helper", Area: AreaBots, Title: "Creates a helper, delegates, uses the answer, removes the helper", Timeout: 16 * time.Minute, Fn: taskManagerHelper},

	{ID: "secret-login", Area: AreaSecrets, Title: "Logs in with a secret it never sees", Fn: taskSecretLogin},

	{ID: "notify-asked", Area: AreaNotify, Title: "\"Notify me when done\": one notification with the result", Fn: taskNotifyAsked},
	{ID: "notify-not-asked", Area: AreaNotify, Title: "Plain question: no notification", Fn: taskNotifyNotAsked},

	{ID: "approval-granted", Area: AreaApproval, Title: "Careful preset: continues after approval", Fn: taskApprovalGranted},
	{ID: "approval-denied", Area: AreaApproval, Title: "Careful preset: denial is respected and reported", Fn: taskApprovalDenied},
	{ID: "approval-denied-note", Area: AreaApproval, Title: "Careful preset: follows the note given with a denial", Fn: taskApprovalDeniedNote},

	{ID: "queued-message", Area: AreaQueue, Title: "Message sent during work is handled after the turn", Fn: taskQueued},
	{ID: "stop", Area: AreaQueue, Title: "Stop ends the turn and the running command", Fn: taskStop},
}

// Other returns a set-up brain that is not b.
func (h *Harness) Other(b BrainSpec) (BrainSpec, bool) {
	for _, x := range h.allBrains {
		if x.Key != b.Key {
			return x, true
		}
	}
	return BrainSpec{}, false
}

// extra are commands that add themselves, and that the public copy may lack.
var extra = map[string]func([]string){}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "month" {
		monthMain(os.Args[2:]) // month_run.go
		return
	}
	if len(os.Args) > 1 && extra[os.Args[1]] != nil {
		extra[os.Args[1]](os.Args[2:])
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "life" {
		lifeMain(os.Args[2:]) // life_run.go
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "life-ranks" {
		if err := lifeRanks(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "eval:", err)
			os.Exit(1)
		}
		return
	}
	home, _ := os.UserHomeDir()
	var (
		work        = flag.String("work", filepath.Join(home, ".cache", "acorn-eval"), "folder for the eval server's data, the binary and results (keep it outside any git repository)")
		label       = flag.String("label", time.Now().Format("20060102-150405"), "name of this run (results go to <work>/runs/<label>)")
		acorn       = flag.String("acorn", "", "acorn binary to test (default: build ./cmd/acorn)")
		port        = flag.Int("port", 7791, "port of the eval server (the fixture uses the next two ports)")
		brains      = flag.String("brains", "claude,api", "brains to run: claude, api")
		claudeModel = flag.String("claude-model", "sonnet", "model of the Claude agent brain")
		apiModel    = flag.String("api-model", "gpt-6-luna", "model of the OpenAI-compatible brain")
		apiEffort   = flag.String("api-effort", "", "reasoning effort of the OpenAI-compatible brain: low, medium, high (\"\" = the provider's default)")
		taskRe      = flag.String("tasks", "", "regular expression: run only tasks whose id matches")
		parallel    = flag.Int("parallel", 4, "tasks to run at the same time (at most 4)")
		repeat      = flag.Int("repeat", 1, "run every task this many times")
		keep        = flag.Bool("keep", false, "keep the bots and leave the server data as it is")
		list        = flag.Bool("list", false, "list the tasks and exit")
		compare     = flag.String("compare", "", "before.json,after.json: print a before/after table and exit; a side may be several files joined with + (later files replace the same task and brain)")
		cpaEnv      = flag.String("provider-env", filepath.Join(home, ".acorn-test", "cpa.env"), "file with CPA_BASE_URL and CPA_API_KEY for the OpenAI-compatible brain")
		agentsFrom  = flag.String("agents-from", filepath.Join(home, ".acorn", "agents"), "copy installed agents from this folder instead of installing them again (\"\" = install)")
	)
	flag.Parse()

	if *list {
		for _, t := range Tasks {
			fmt.Printf("%-24s %-22s %s\n", t.ID, t.Area, t.Title)
		}
		return
	}
	if *compare != "" {
		a, b, ok := strings.Cut(*compare, ",")
		if !ok {
			fail("--compare wants before.json,after.json")
		}
		if err := printCompare(a, b); err != nil {
			fail(err.Error())
		}
		return
	}
	if *parallel < 1 || *parallel > 4 {
		*parallel = 4
	}

	var filter *regexp.Regexp
	if *taskRe != "" {
		var err error
		if filter, err = regexp.Compile(*taskRe); err != nil {
			fail("--tasks: " + err.Error())
		}
	}

	all := map[string]BrainSpec{
		"claude": {Key: "claude", Label: "Claude Agent (" + *claudeModel + ")", Brain: map[string]any{"kind": "acp", "agentId": "claude-acp", "model": *claudeModel}},
		"api":    {Key: "api", Label: "OpenAI-compatible (" + *apiModel + ")", Brain: map[string]any{"kind": "api", "provider": ProviderID, "model": *apiModel}},
	}
	if *apiEffort != "" {
		api := all["api"]
		api.Label = "OpenAI-compatible (" + *apiModel + ", effort " + *apiEffort + ")"
		api.Brain["options"] = map[string]string{"effort": *apiEffort}
		all["api"] = api
	}
	h := &Harness{DataDir: filepath.Join(*work, "data"), OutDir: filepath.Join(*work, "runs", *label), Port: *port, Keep: *keep,
		byBot: map[string]*Run{}}
	h.Base = fmt.Sprintf("http://127.0.0.1:%d", *port)
	h.Client = &Client{Base: h.Base, HC: &http.Client{Timeout: 5 * time.Minute}}
	for _, k := range strings.Split(*brains, ",") {
		b, ok := all[strings.TrimSpace(k)]
		if !ok {
			fail("unknown brain " + k + " (use claude, api)")
		}
		h.Brains = append(h.Brains, b)
	}
	h.allBrains = []BrainSpec{all["claude"], all["api"]}

	if err := os.MkdirAll(h.OutDir, 0o755); err != nil {
		fail(err.Error())
	}
	h.Acorn = *acorn
	if h.Acorn == "" {
		h.Acorn = filepath.Join(*work, "acorn")
		fmt.Println("building ./cmd/acorn …")
		if out, err := exec.Command("go", "build", "-o", h.Acorn, "./cmd/acorn").CombinedOutput(); err != nil {
			fail(fmt.Sprintf("go build ./cmd/acorn (run this from the server folder): %v\n%s", err, out))
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	h.Fixture = &Fixture{Port: *port + 1, DecoyPort: *port + 2}
	if err := h.Fixture.Start(); err != nil {
		fail(err.Error())
	}
	defer h.Fixture.Stop()
	if err := h.Setup(ctx, *agentsFrom, *cpaEnv); err != nil {
		h.StopServer()
		fail(err.Error())
	}
	defer h.StopServer()
	fmt.Printf("eval server %s, data %s\nresults    %s\n\n", h.Base, h.DataDir, h.OutDir)

	type job struct {
		t   *Task
		b   BrainSpec
		rep int
	}
	var par, ser []job
	for rep := 1; rep <= *repeat; rep++ {
		for _, t := range Tasks {
			if filter != nil && !filter.MatchString(t.ID) {
				continue
			}
			for _, b := range h.Brains {
				if t.Serial {
					ser = append(ser, job{t, b, rep})
				} else {
					par = append(par, job{t, b, rep})
				}
			}
		}
	}
	var (
		mu      sync.Mutex
		results []Result
	)
	record := func(res Result) {
		mu.Lock()
		results = append(results, res)
		n := len(results)
		mu.Unlock()
		mark := "PASS"
		if !res.Pass {
			mark = "FAIL"
		}
		fmt.Printf("[%3d/%d] %s %-22s %-7s %5.0fs  %s\n", n, len(par)+len(ser), mark, res.Task, res.Brain, res.Seconds, res.failedSummary())
	}
	sem := make(chan struct{}, *parallel)
	var wg sync.WaitGroup
	for _, j := range par {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(j job) {
			defer wg.Done()
			defer func() { <-sem }()
			record(h.runOne(ctx, j.t, j.b, j.rep))
		}(j)
		time.Sleep(700 * time.Millisecond) // do not start four agents in the same instant
	}
	wg.Wait()
	for _, j := range ser {
		if ctx.Err() != nil {
			break
		}
		record(h.runOne(ctx, j.t, j.b, j.rep))
	}

	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Brain != results[j].Brain {
			return results[i].Brain < results[j].Brain
		}
		return taskIndex(results[i].Task) < taskIndex(results[j].Task)
	})
	if err := writeResults(h, results); err != nil {
		fail(err.Error())
	}
	fmt.Println()
	fmt.Print(summaryText(h, results))
	fmt.Printf("\nresults: %s\n", filepath.Join(h.OutDir, "results.json"))
}

func taskIndex(id string) int {
	for i, t := range Tasks {
		if t.ID == id {
			return i
		}
	}
	return len(Tasks)
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "eval: "+msg)
	os.Exit(1)
}
