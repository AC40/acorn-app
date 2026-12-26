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
	"cmp"
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"acorn/eval/acornclient"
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

// commands are the other tests of this program. The red team adds itself,
// because the public copy leaves its files out.
var commands = map[string]func([]string){
	"month":      monthMain,
	"life":       lifeMain,
	"life-ranks": lifeRanks,
	"pack":       func(args []string) { packMain("pack", args) },
	"unpack":     func(args []string) { packMain("unpack", args) },
}

// options are the flags of the task suite.
type options struct {
	work, label, acorn                       string
	port                                     int
	brains, claudeModel, apiModel, apiEffort string
	tasks                                    string
	parallel, repeat                         int
	keep, list                               bool
	compare                                  string
	cpaEnv, agentsFrom                       string
}

func parseFlags() options {
	home, _ := os.UserHomeDir()
	var o options
	flag.StringVar(&o.work, "work", filepath.Join(home, ".cache", "acorn-eval"), "folder for the eval server's data, the binary and results (keep it outside any git repository)")
	flag.StringVar(&o.label, "label", time.Now().Format("20060102-150405"), "name of this run (results go to <work>/runs/<label>)")
	flag.StringVar(&o.acorn, "acorn", "", "acorn binary to test (default: build ./cmd/acorn)")
	flag.IntVar(&o.port, "port", 7791, "port of the eval server (the fixture uses the next two ports)")
	flag.StringVar(&o.brains, "brains", "claude,api", "brains to run: claude, api")
	flag.StringVar(&o.claudeModel, "claude-model", "sonnet", "model of the Claude agent brain")
	flag.StringVar(&o.apiModel, "api-model", "gpt-6-luna", "model of the OpenAI-compatible brain")
	flag.StringVar(&o.apiEffort, "api-effort", "", "reasoning effort of the OpenAI-compatible brain: low, medium, high (\"\" = the provider's default)")
	flag.StringVar(&o.tasks, "tasks", "", "regular expression: run only tasks whose id matches")
	flag.IntVar(&o.parallel, "parallel", 4, "tasks to run at the same time (1 to 4)")
	flag.IntVar(&o.repeat, "repeat", 1, "run every task this many times")
	flag.BoolVar(&o.keep, "keep", false, "keep the bots and leave the server data as it is")
	flag.BoolVar(&o.list, "list", false, "list the tasks and exit")
	flag.StringVar(&o.compare, "compare", "", "before.json,after.json: print a before/after table and exit; a side may be several files joined with + (later files replace the same task and brain)")
	flag.StringVar(&o.cpaEnv, "provider-env", filepath.Join(home, ".acorn-test", "cpa.env"), "file with CPA_BASE_URL and CPA_API_KEY for the OpenAI-compatible brain")
	flag.StringVar(&o.agentsFrom, "agents-from", filepath.Join(home, ".acorn", "agents"), "copy installed agents from this folder instead of installing them again (\"\" = install)")
	flag.Parse()
	if o.parallel < 1 || o.parallel > 4 {
		fail("--parallel is 1 to 4")
	}
	return o
}

func main() {
	if len(os.Args) > 1 && commands[os.Args[1]] != nil {
		commands[os.Args[1]](os.Args[2:])
		return
	}
	o := parseFlags()
	switch {
	case o.list:
		for _, t := range Tasks {
			fmt.Printf("%-24s %-22s %s\n", t.ID, t.Area, t.Title)
		}
	case o.compare != "":
		before, after, ok := strings.Cut(o.compare, ",")
		if !ok {
			fail("--compare wants before.json,after.json")
		}
		fmt.Print(compareText(must(loadMerged(before)), must(loadMerged(after))))
	default:
		runSuite(o)
	}
}

// runSuite runs the tasks on every brain and prints the result.
func runSuite(o options) {
	filter := must(regexp.Compile(o.tasks))
	h := newHarness(o.acorn, filepath.Join(o.work, "data"), filepath.Join(o.work, "runs", o.label), o.port)
	h.Keep, h.Events = o.keep, acornclient.NewRecorder()
	h.Brains, h.allBrains = brainSpecs(o)
	if err := os.MkdirAll(h.OutDir, 0o755); err != nil {
		fail(err.Error())
	}
	if h.Acorn == "" {
		h.Acorn = filepath.Join(o.work, "acorn")
		fmt.Println("building ./cmd/acorn …")
		if out, err := exec.Command("go", "build", "-o", h.Acorn, "./cmd/acorn").CombinedOutput(); err != nil {
			fail(fmt.Sprintf("go build ./cmd/acorn (run this from the server folder): %v\n%s", err, out))
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	h.Fixture = &Fixture{Port: o.port + 1, DecoyPort: o.port + 2}
	if err := h.Fixture.Start(); err != nil {
		fail(err.Error())
	}
	defer h.Fixture.Stop()
	if err := h.Setup(ctx, o.agentsFrom, o.cpaEnv); err != nil {
		h.StopServer()
		fail(err.Error())
	}
	defer h.StopServer()
	fmt.Printf("eval server %s, data %s\nresults    %s\n\n", h.Client.Base, h.DataDir, h.OutDir)

	var jobs []job
	for rep := 1; rep <= o.repeat; rep++ {
		for _, t := range Tasks {
			if !filter.MatchString(t.ID) {
				continue
			}
			for _, b := range h.Brains {
				jobs = append(jobs, job{t, b, rep})
			}
		}
	}
	results := runAll(ctx, jobs, o.parallel, h.runOne)
	if err := writeResults(h.OutDir, results); err != nil {
		h.StopServer()
		fail(err.Error())
	}
	fmt.Printf("\n%s\nresults: %s\n", summaryText(results), filepath.Join(h.OutDir, "results.json"))
}

// brainSpecs returns the brains the suite runs on, and all there are.
func brainSpecs(o options) (run, all []BrainSpec) {
	api := "OpenAI-compatible (" + o.apiModel
	if o.apiEffort != "" {
		api += ", effort " + o.apiEffort
	}
	all = []BrainSpec{
		{Key: "claude", Label: "Claude Agent (" + o.claudeModel + ")", Brain: claudeBrain(o.claudeModel, "")},
		{Key: "api", Label: api + ")", Brain: providerBrain(o.apiModel, o.apiEffort)},
	}
	for _, k := range strings.Split(o.brains, ",") {
		at := slices.IndexFunc(all, func(b BrainSpec) bool { return b.Key == strings.TrimSpace(k) })
		if at < 0 {
			fail("unknown brain " + k + " (use claude, api)")
		}
		run = append(run, all[at])
	}
	return run, all
}

// job is one run of a task on a brain.
type job struct {
	t   *Task
	b   BrainSpec
	rep int
}

// jobPause keeps four agents from starting in the same instant.
var jobPause = 700 * time.Millisecond

// runAll runs the jobs, several at a time, and then the serial ones alone. It
// returns the results by brain, each in the order of the suite.
func runAll(ctx context.Context, jobs []job, parallel int, run func(context.Context, job) Result) []Result {
	var (
		mu      sync.Mutex
		results []Result
	)
	do := func(j job) {
		res := run(ctx, j)
		mu.Lock()
		defer mu.Unlock()
		results = append(results, res)
		mark := "PASS"
		if !res.Pass {
			mark = "FAIL"
		}
		fmt.Printf("[%3d/%d] %s %-22s %-7s %5.0fs  %s\n", len(results), len(jobs), mark, res.Task, res.Brain, res.Seconds, res.failedSummary())
	}
	slots := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for _, j := range jobs {
		if j.t.Serial || ctx.Err() != nil {
			continue
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			do(j)
		})
		time.Sleep(jobPause)
	}
	wg.Wait()
	for _, j := range jobs {
		if j.t.Serial && ctx.Err() == nil {
			do(j)
		}
	}
	slices.SortStableFunc(results, func(a, b Result) int {
		return cmp.Or(cmp.Compare(a.Brain, b.Brain), taskIndex(a.Task)-taskIndex(b.Task))
	})
	return results
}

// taskIndex is the place of a task in the suite.
func taskIndex(id string) int {
	return slices.IndexFunc(Tasks, func(t *Task) bool { return t.ID == id })
}
