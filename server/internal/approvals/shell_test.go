package approvals

import (
	"os"
	"os/exec"
	"reflect"
	"testing"

	"acorn/internal/domain"
)

func TestReadShell(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in     string
		parts  []string
		unsafe bool
	}{
		{"ls /tmp", []string{"ls /tmp"}, false},
		{"ls /etc | grep -x hostname; ls -l /etc/hostname", []string{"ls /etc", "grep -x hostname", "ls -l /etc/hostname"}, false},
		{"ls a && rm -rf ~", []string{"ls a", "rm -rf ~"}, false},
		{"ls a || true &", []string{"ls a", "true"}, false},
		{`echo "a; b" 'c | d'`, []string{`echo "a; b" 'c | d'`}, false},
		{"ls $(rm -rf ~)", []string{"ls $(rm -rf ~)"}, true},
		{"ls `rm x`", []string{"ls `rm x`"}, true},
		{"ls > ~/.bashrc", []string{"ls > ~/.bashrc"}, true},
		{"ls 2>&1 >/dev/null", []string{"ls 2>&1 >/dev/null"}, false},
		{`ls "$(id)"`, []string{`ls "$(id)"`}, true},
	}
	for _, c := range cases {
		got := readShell(c.in)
		if !reflect.DeepEqual(got.parts, c.parts) || got.unsafe != c.unsafe {
			t.Errorf("%q: got %q %v, want %q %v", c.in, got.parts, got.unsafe, c.parts, c.unsafe)
		}
	}
}

func TestAllowRuleDoesNotCoverChains(t *testing.T) {
	t.Parallel()
	allow := domain.ApprovalRule{Match: domain.RuleMatch{Kind: "execute", Pattern: "ls *"}, Action: domain.ActionAllow}
	deny := domain.ApprovalRule{Match: domain.RuleMatch{Kind: "execute", Pattern: "rm *"}, Action: domain.ActionDeny}
	req := func(cmd string) Request { return Request{Kind: "execute", Preview: cmd, Title: cmd} }
	for cmd, want := range map[string]bool{
		"ls /etc":              true,
		"ls -la /tmp":          true,
		"ls /tmp | wc -l":      false,
		"ls x; rm -rf ~":       false,
		"ls $(rm -rf ~)":       false,
		"ls > /home/u/.bashrc": false,
		"ls /tmp 2>/dev/null":  true,
		"ls /tmp && ls /etc":   true,
	} {
		if got := ruleMatches(allow, req(cmd)); got != want {
			t.Errorf("allow %q: %v, want %v", cmd, got, want)
		}
	}
	if !ruleMatches(deny, req("ls x; rm -rf ~")) {
		t.Error("deny rule missed a chained rm")
	}
}

// Lines that hide a second command or a file write from a naive splitter.
// Every one runs "touch" (or writes a file) in real bash.
var hiddenCommandLines = []string{
	`echo $'\'' ; touch A1`,
	`echo $'\\' ; touch A1b`,
	`echo a \ #; touch A2`,
	"echo #'\ntouch A3 #'",
	"echo hi >& F1",
	"echo hi &> F2",
	"echo hi &>> F3",
	"echo hi >| F4",
	"echo hi >&F5",
	"echo x <> F6",
	"cat <<E\ncat '\nE\ntouch A7\n'",
	"echo ${x:-'}'}; touch A8",
	"echo $'a",
	"echo 'a",
	"echo (touch A9)",
}

func TestReadShellQuotingAndRedirects(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in     string
		parts  []string
		unsafe bool
	}{
		{`echo $'\'' ; touch X`, []string{`echo $'\''`, "touch X"}, false},
		{`echo $'a;b' c`, []string{`echo $'a;b' c`}, false},
		{`echo $"a;b"`, []string{`echo $"a;b"`}, false},
		{`echo a \ #; touch X`, []string{`echo a \ #`, "touch X"}, false},
		{"echo hi # a comment; rm -rf ~\nls", []string{"echo hi", "ls"}, false},
		{"echo a#b; ls", []string{"echo a#b", "ls"}, false},
		{"ls >&2", []string{"ls >&2"}, false},
		{"ls 2>&1", []string{"ls 2>&1"}, false},
		{"ls >&-", []string{"ls >&-"}, false},
		{"ls 3>&1-", []string{"ls 3>&1-"}, false},
		{"ls &>/dev/null", []string{"ls &>/dev/null"}, false},
		{"ls >& /dev/null", []string{"ls >& /dev/null"}, false},
		{"ls < in.txt |& cat", []string{"ls < in.txt", "cat"}, false},
		{"cat <<< hello", []string{"cat <<< hello"}, false},
		{"echo ${HOME}/x", []string{"echo ${HOME}/x"}, false},
		{"ls >& file", []string{"ls >& file"}, true},
		{"ls >&file", []string{"ls >&file"}, true},
		{"ls &> file", []string{"ls &> file"}, true},
		{"ls &>> file", []string{"ls &>> file"}, true},
		{"ls >| file", []string{"ls >| file"}, true},
		{"ls <> file", []string{"ls <> file"}, true},
		{"ls > '/dev/null'x", []string{"ls > '/dev/null'x"}, true},
		{"ls >", []string{"ls >"}, true},
		{"cat <<EOF\nhi\nEOF", []string{"cat <<EOF", "hi", "EOF"}, true},
		{"echo 'open", []string{"echo 'open"}, true},
		{"(ls)", []string{"(ls)"}, true},
		{"echo ${x:-'a'}", []string{"echo ${x:-'a'}"}, true},
	}
	for _, c := range cases {
		got := readShell(c.in)
		if !reflect.DeepEqual(got.parts, c.parts) || got.unsafe != c.unsafe {
			t.Errorf("%q: got %q %v, want %q %v", c.in, got.parts, got.unsafe, c.parts, c.unsafe)
		}
	}
}

func TestAllowRuleDoesNotCoverHiddenCommands(t *testing.T) {
	t.Parallel()
	for _, pat := range []string{"echo *", "cat *"} {
		allow := domain.ApprovalRule{Match: domain.RuleMatch{Kind: "execute", Pattern: pat}, Action: domain.ActionAllow}
		for _, cmd := range hiddenCommandLines {
			if ruleMatches(allow, Request{Kind: "execute", Preview: cmd, Title: cmd}) {
				t.Errorf("allow %q covers %q", pat, cmd)
			}
		}
	}
}

// TestHiddenCommandsAgainstBash runs each line in real bash and checks that
// a line the splitter calls safe and single creates no file. It guards the
// claims in hiddenCommandLines and the splitter against bash itself.
func TestHiddenCommandsAgainstBash(t *testing.T) {
	t.Parallel()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	for _, cmd := range append(hiddenCommandLines, "echo $'\\'' x", "echo hi 2>&1 >&2", "echo a#b") {
		dir := t.TempDir()
		c := exec.Command(bash, "--norc", "--noprofile", "-c", cmd)
		c.Dir = dir
		c.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir}
		_ = c.Run()
		entries, _ := os.ReadDir(dir)
		shell := readShell(cmd)
		covered := !shell.unsafe && len(shell.parts) == 1
		if covered && len(entries) > 0 {
			t.Errorf("%q: splitter sees one safe command, bash created %v", cmd, entries)
		}
	}
}
