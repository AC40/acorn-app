package app

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/sandbox"
	"acorn/internal/store"
)

// A server that stops ends the turns while their tools still answer, so none
// goes on without them to a wrong end. The next start finds the turn as
// interrupted. Live connections do not hold the stop up.
func TestAStopCutsTurnsBeforeTheirToolsGo(t *testing.T) {
	t.Parallel()
	for name, restart := range map[string]bool{"stop": false, "restart for a backup": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data := t.TempDir()
			ln := must(net.Listen("tcp", "127.0.0.1:0"))(t)
			addr := ln.Addr().String()
			working := make(chan struct{}, 1)
			a := stopApp(t, data, usesTools(addr, working))
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			served := make(chan error, 1)
			go func() { served <- a.Serve(ctx, ln) }()

			_, tok := addDevice(t, a, "Mac")
			ws, _, err := websocket.Dial(t.Context(), "ws://"+addr+"/api/ws?token="+tok, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ws.CloseNow()
			ws.SetReadLimit(-1)
			wsEnd := make(chan error, 1)
			go func() {
				for {
					if _, _, err := ws.Read(context.Background()); err != nil {
						wsEnd <- err
						return
					}
				}
			}()
			bot := must(a.Bots.Create(t.Context(), domain.BotInput{Name: domain.Ptr("Ann"), Brain: &domain.Brain{Kind: "acp", AgentID: "fake"}}))(t)
			// An agent on another machine: no turn ends it.
			far := must(openTools(addr, bot.ID, must(a.Tokens.Token(t.Context(), bot.ID))(t)))(t)
			defer far.Close()
			must(a.Engine.SendUserMessage(t.Context(), bot.ID, engine.MessageInput{Text: "do the work"}))(t)
			select {
			case <-working:
			case <-time.After(30 * time.Second):
				t.Fatal("the turn did not begin its work")
			}

			began := time.Now()
			if restart {
				a.restart <- struct{}{}
			} else {
				stop()
			}
			select {
			case err := <-served:
				if restart != errors.Is(err, ErrRestart) || !restart && err != nil {
					t.Errorf("the server ended with %v", err)
				}
			case <-time.After(60 * time.Second):
				t.Fatal("the server does not stop")
			}
			if took := time.Since(began); took > 5*time.Second {
				t.Errorf("the stop took %s, although nothing was left to wait for", took)
			}
			select {
			case <-wsEnd:
			case <-time.After(5 * time.Second):
				t.Error("the connection of the app is still open")
			}
			if err := a.Close(); err != nil {
				t.Fatal(err)
			}

			a = stopApp(t, data, fakeruntime.Echo)
			defer func() { a.Engine.Stop(); a.Close() }()
			// The next start goes on with the turns that have no end.
			if left := must(a.Store.RunningTurns(t.Context()))(t); len(left) != 1 {
				t.Errorf("%d turns wait for the next start, want the one that was cut off", len(left))
			}
			if err := a.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			// It goes on by itself: it only read.
			for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				var said []string
				items, _, _ := a.Store.ListItems(t.Context(), bot.ThreadID, 0, 0, 100)
				for _, it := range items {
					var d domain.SystemData
					if it.Kind == domain.KindSystem && json.Unmarshal(it.Data, &d) == nil && domain.Deref(d.Code) == "restarted" {
						return
					}
					said = append(said, string(it.Kind)+": "+domain.Deref(it.Text))
				}
				if time.Now().After(end) {
					t.Fatalf("the user does not see that the turn was interrupted:\n%s", strings.Join(said, "\n"))
				}
			}
		})
	}
}

func stopApp(t *testing.T, data string, script fakeruntime.Script) *App {
	t.Helper()
	return must(New(context.Background(), Options{DataDir: data, Sealer: store.NewDevSealer(), Full: true, AgentHome: t.TempDir(), RegistryURL: "-", SandboxMode: sandbox.ModeOff,
		Factories: []runtime.Factory{&fakeruntime.Factory{Kind: "acp", AgentID: "fake", Script: script}}}))(t)
}

// openTools opens a session with the tools of a bot, with the stream on which
// the server could say something by itself.
func openTools(addr, botID, tok string) (*mcp.ClientSession, error) {
	return mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "1"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: "http://" + addr + "/mcp/bots/" + botID, HTTPClient: &http.Client{Transport: bearer{tok, &http.Transport{}}}, MaxRetries: -1}, nil)
}

// usesTools plays an agent program: it has a session with Acorn's tools and a
// stream open, and calls them again and again. Without them it gives up with
// an answer, as a real one does.
func usesTools(addr string, working chan<- struct{}) fakeruntime.Script {
	return func(ctx context.Context, r *fakeruntime.Runtime, _ runtime.PromptRequest) (runtime.TurnResult, error) {
		// A program does not hear of the stop of the server by itself, and it
		// stays there after its turn.
		cs, err := openTools(addr, r.Config().BotID, r.Config().Env["ACORN_BOT_TOKEN"])
		if err != nil {
			return runtime.TurnResult{}, err
		}
		go func() {
			for !r.Closed() {
				time.Sleep(20 * time.Millisecond)
			}
			cs.Close()
		}()
		for n := 0; ; n++ {
			if ctx.Err() != nil {
				return runtime.TurnResult{StopReason: runtime.StopCancelled}, nil
			}
			if _, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "memory_search", Arguments: map[string]any{"query": "x"}}); err != nil {
				const text = "I have no tools, so I leave it."
				r.Say(text)
				return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: text}, nil
			}
			if n == 3 {
				working <- struct{}{}
			}
			select {
			case <-ctx.Done():
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
}
