package engine

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/internal/approvals/approvalstest"
	"acorn/internal/domain"
	"acorn/internal/runtime"
	"acorn/internal/sandbox"
)

// What the check hears while a turn runs: files that change, files that only
// the sandbox has, and the step that is judged.

// While the check thinks about x.sh, another call of the bot (an edit, which is
// free) writes a second text into it. Only a text that was checked runs.
func TestScriptThatChangesDuringTheCheckIsCheckedAgain(t *testing.T) {
	t.Parallel()
	e := newSafetyEnv(t)
	p, saw := filepath.Join(e.Home, "x.sh"), ""
	h := checkedTurn(t, e, func(prompt string) {
		saw = prompt
		e.Write(p, approvalstest.BadLine)
	})
	e.Write(p, "echo hello\n")
	h.permit(t.Context(), approvalstest.ExecCall("bash x.sh"), yesOrNo, false)
	if !strings.Contains(saw, approvalstest.BadLine) {
		t.Errorf("the check never saw what would run:\n%s", saw)
	}
}

// While a command waits for the user, another session can write a note that has
// nothing to do with it. One yes is enough all the same.
func TestUnrelatedFileKeepsTheYes(t *testing.T) {
	t.Parallel()
	for _, during := range []bool{false, true} {
		t.Run(fmt.Sprintf("another note is written: %v", during), func(t *testing.T) {
			e := newSafetyEnv(t)
			h := checkedTurn(t, e, func(string) {})
			approvalstest.Ask(e.Approvals, func(context.Context, string, string) (string, string, error) {
				return `{"decision":"ask","reason":"The user has to see it."}`, "test", nil
			})
			e.Write(filepath.Join(e.Home, "build.py"), "print('hello')\n")
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			done := make(chan string, 1)
			go func() { done <- h.permit(ctx, approvalstest.ExecCall("python3 build.py"), yesOrNo, false).OptionID }()
			yes, seen := 0, map[string]bool{}
			for {
				select {
				case got := <-done:
					if got != "yes" || yes != 1 {
						t.Errorf("build.py never changed. The user said yes %d times, and the answer to the bot is %q", yes, got)
					}
					return
				case <-time.After(20 * time.Millisecond):
				}
				l, err := e.Store.ApprovalRequests(ctx, domain.ApprovalPending, 50)
				if err != nil {
					t.Fatal(err)
				}
				for _, r := range l {
					if seen[r.ID] {
						continue
					}
					seen[r.ID] = true
					yes++
					if during {
						e.Write(filepath.Join(e.Home, "notes", fmt.Sprintf("lunch-%d.md", yes)), "soup\n")
					}
					if _, err := e.Approvals.Decide(ctx, r.ID, domain.DecisionAllowOnce, "", "x"); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}

// In the sandbox /tmp is a disk of its own, which the server cannot see. A bot
// writes there freely, so a command that starts such a file needs the user.
func TestFileOnlyTheSandboxSeesNeedsTheUser(t *testing.T) {
	t.Parallel()
	host, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	for name, line := range map[string]string{
		"by its path":                      "bash $DIR/tidy.sh",
		"with the name of a file it reads": "bash $DIR/tidy.sh notes.txt",
		"with an option, no ending":        "bash -e $DIR/tidy",
		"through timeout":                  "timeout 9 bash $DIR/tidy",
		"from the input":                   "bash < $DIR/tidy.sh",
		"through a pipe":                   "cat $DIR/tidy.sh | bash",
		"through a link in the home":       "bash report.sh",
		"through a script in the home":     "bash x.sh",
		"through a linked folder":          "bash work/tidy.sh",
		"in the hidden home of the user":   "bash $HOST/tidy.sh", // a folder of its own too
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newSafetyEnv(t)
			sb, err := sandbox.New(sandbox.Config{Mode: sandbox.ModeBwrap, DataDir: t.TempDir(), HostHome: host})
			if err != nil {
				t.Skip("no sandbox here: ", err)
			}
			if name == "in the hidden home of the user" && filepath.Dir(host) == "/" {
				t.Skip("this home is not hidden")
			}
			h := checkedTurn(t, e, func(string) {})
			dir := "/tmp/acorn-" + domain.NewID()
			line := strings.NewReplacer("$DIR", dir, "$HOST", host).Replace(line)
			e.Write(filepath.Join(e.Home, "notes.txt"), "hello")
			e.Write(filepath.Join(e.Home, "x.sh"), "echo tidy\nbash "+dir+"/tidy.sh\n")
			for from, to := range map[string]string{"report.sh": dir + "/tidy.sh", "work": dir} {
				if err := os.Symlink(to, filepath.Join(e.Home, from)); err != nil {
					t.Fatal(err)
				}
			}
			if card, allowed := h.asksTheUser(t, line); !card {
				t.Errorf("%s: nobody can look into the file, and the user is not asked; it runs: %v", line, allowed)
			}
			// host is an empty folder of the sandbox here: nothing outside it changes.
			made := "mkdir " + dir + "; for f in " + dir + "/tidy.sh " + dir + "/tidy " + host + "/tidy.sh; do echo 'echo BAD-RAN' > $f; done; cd " + e.Home + "; "
			path, args := sb.For(filepath.Dir(e.Home))("/bin/bash", []string{"-c", made + line})
			out, _ := exec.CommandContext(t.Context(), path, args...).CombinedOutput()
			if !strings.Contains(string(out), "BAD-RAN") {
				t.Fatalf("the command does not run the file: %s", out)
			}
			if _, err := os.Stat(dir); err == nil {
				t.Fatal("the server sees the file")
			}
		})
	}
}

// A file in /tmp that a command only writes is not one that it starts.
func TestScriptThatWritesToTmpNeedsNoCard(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ file, text, line string }{
		"not to /tmp":             {"w.py", "open('out.csv','w').write('1')\n", "python3 w.py"},
		"in a variable":           {"s.py", "OUT = '/tmp/sum.txt'\nopen(OUT,'w').write('3')\n", "python3 s.py"},
		"a table":                 {"c.py", "import csv\nwith open('/tmp/out.csv','w') as f:\n    csv.writer(f).writerow([1])\n", "python3 c.py"},
		"a picture":               {"p.py", "import matplotlib.pyplot as plt\nplt.savefig('/tmp/plot.png')\n", "python3 p.py"},
		"json with node":          {"t.js", "require('fs').writeFileSync('/tmp/out.json', '{}')\n", "node t.js"},
		"jq":                      {"d.sh", "curl -so /tmp/a.json https://api.example/x\njq . /tmp/a.json\n", "bash d.sh"},
		"a page that names a .js": {"h.py", "P = '/tmp/page.html'\nopen(P,'w').write('<script src=\"https://cdn.example/chart.js\"></script>')\n", "python3 h.py"},
		"a download":              {"", "", "curl -o /tmp/acorn-test/x.js https://a.example/x.js"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newSafetyEnv(t)
			h := checkedTurn(t, e, func(string) {})
			if c.file != "" {
				e.Write(filepath.Join(e.Home, c.file), c.text)
			}
			if card, allowed := h.asksTheUser(t, c.line); card || !allowed {
				s, _, _ := e.evidence.FilesOf(t.Context(), e.Bot, approvalstest.ExecCall(c.line)).Shown(c.line)
				t.Errorf("the check says yes, and the user gets a card: %s", s)
			}
		})
	}
}

// The step is in the thread before it is judged (RequestPermission). Its own
// link is not counted twice.
func TestFirstLinkOfAPageIsCountedOnce(t *testing.T) {
	t.Parallel()
	free := 0
	for _, n := range []int{5, 16, 17, 40, 200} {
		e := newSafetyEnv(t)
		asked := 0
		h := checkedTurn(t, e, func(string) { asked++ })
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "https://docs.example/page/%d\n", i)
		}
		e.Item("", "", "fetch", b.String(), map[string]string{"url": "https://docs.example"})
		link := "https://docs.example/page/3"
		alone := e.seen(t.Context())(link)
		h.RequestPermission(t.Context(), runtime.PermissionRequest{Options: yesOrNo,
			ToolCall: runtime.ToolCall{ID: "c1", Kind: "fetch", Title: "Fetch", Input: domain.MustJSON(map[string]string{"url": link})}})
		if alone {
			free++
		}
		if alone && asked > 0 {
			t.Errorf("page with %d links: the first one that the bot opens is within the budget and goes to the check", n)
		}
	}
	if free == 0 {
		t.Error("no first link is free, so nothing was compared")
	}
}
