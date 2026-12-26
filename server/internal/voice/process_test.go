package voice

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestProcessStartsAgainAfterACrash(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "x.log")
	log := slog.New(slog.DiscardHandler)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	starts := 0
	p := &process{name: "x", log: log, out: &logFile{path: path, log: log}, cmd: func() *exec.Cmd {
		if starts++; starts == 1 {
			return exec.CommandContext(ctx, "sh", "-c", "echo crash; exit 3")
		}
		return exec.CommandContext(ctx, "sh", "-c", "echo again; exec sleep 60")
	}}
	done := make(chan struct{})
	go func() { defer close(done); p.run(ctx) }()
	until(t, "started again", func() bool { raw, _ := os.ReadFile(path); return string(raw) == "crash\nagain\n" })
	if ok, e := p.state(); !ok || e != "" {
		t.Fatalf("running %v, error %q", ok, e)
	}
	cancel()
	<-done
	if ok, _ := p.state(); ok {
		t.Fatal("still running after the end")
	}
}

func TestLogStaysSmallWhileTheProgramRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.log")
	l := &logFile{path: path, log: slog.New(slog.DiscardHandler)}
	defer l.Close()
	line := []byte(strings.Repeat("a", 1<<20-1) + "\n")
	for range 12 {
		if n, err := l.Write(line); n != len(line) || err != nil {
			t.Fatal(n, err)
		}
	}
	_, _ = l.Write([]byte("last\n"))
	for _, p := range []string{path, path + ".1"} {
		st, err := os.Stat(p)
		if err != nil || st.Size() > maxLog || st.Size() == 0 {
			t.Fatalf("%s: %v %v", p, st, err)
		}
	}
	if raw, _ := os.ReadFile(path); !strings.HasSuffix(string(raw), "last\n") {
		t.Fatal("the last line is not in the log")
	}
}

func TestLogThatCannotBeWrittenIsToldOnce(t *testing.T) {
	var told bytes.Buffer
	l := &logFile{path: filepath.Join(t.TempDir(), "missing", "x.log"), log: slog.New(slog.NewTextHandler(&told, nil))}
	for range 3 {
		if n, err := l.Write([]byte("abc")); n != 3 || err != nil {
			t.Fatalf("the program would stop: %d %v", n, err)
		}
	}
	if n := strings.Count(told.String(), "cannot write the log"); n != 1 {
		t.Fatalf("told %d times", n)
	}
}
