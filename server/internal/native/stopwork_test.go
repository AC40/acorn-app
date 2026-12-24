package native

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"acorn/internal/runtime"
)

func TestStopCommandGoesOn(t *testing.T) {
	p := &hooked{scripted: scripted{replies: []ChatResponse{bash("t1", "echo before; sleep 20"), say("went on")}}}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{Provider: p, NoLastLook: true})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, &host{})
	if err := r.StopWork(context.Background(), "t1"); !errors.Is(err, runtime.ErrNotRunning) {
		t.Fatal(err)
	}
	go func() {
		for range 200 {
			time.Sleep(20 * time.Millisecond)
			if r.StopWork(context.Background(), "t1") == nil {
				return
			}
		}
	}()
	start := time.Now()
	res, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: steerText("do it")})
	if err != nil || res.FinalText != "went on" || res.StopReason != runtime.StopEndTurn || time.Since(start) > 10*time.Second {
		t.Fatalf("%v %+v after %v", err, res, time.Since(start))
	}
	last := p.seen[1][len(p.seen[1])-1]
	if txt := last.Parts[0].Text; !strings.Contains(txt, "The user stopped this command") {
		t.Fatalf("the model is told: %q", txt)
	}
}
