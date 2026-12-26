package acp

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTerminalOutputLimit(t *testing.T) {
	ts := &Terminals{Dir: t.TempDir(), Env: os.Environ()}
	lim := int64(10)
	id, err := ts.Create(CreateTerminalRequest{Command: "printf 'abcdefghijklmnopqrstuvwxyz'", OutputByteLimit: &lim})
	if err != nil {
		t.Fatal(err)
	}
	st, _ := ts.Wait(context.Background(), id)
	out, _ := ts.Output(id)
	if *st.ExitCode != 0 || out.Output != "qrstuvwxyz" || !out.Truncated {
		t.Errorf("%+v %+v", st, out)
	}
	id2, _ := ts.Create(CreateTerminalRequest{Command: "sleep", Args: []string{"30"}})
	start := time.Now()
	_ = ts.Kill(id2)
	st2, _ := ts.Wait(context.Background(), id2)
	if st2.Signal == nil || time.Since(start) > 5*time.Second {
		t.Errorf("kill: %+v", st2)
	}
}

func TestTerminalsStartedAtOnceStayUnderTheCap(t *testing.T) {
	ts := &Terminals{Dir: t.TempDir(), Env: os.Environ()}
	defer ts.CloseAll()
	var started atomic.Int64
	var wg sync.WaitGroup
	for range 3 * maxTerminals {
		wg.Go(func() {
			if _, err := ts.Create(CreateTerminalRequest{Command: "sleep", Args: []string{"30"}}); err == nil {
				started.Add(1)
			}
		})
	}
	wg.Wait()
	if n := started.Load(); n != maxTerminals {
		t.Errorf("%d terminals run, the cap is %d", n, maxTerminals)
	}
}
