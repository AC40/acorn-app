// Command acorn is the Acorn server: a home for persistent AI bots.
//
//	acorn setup    first run: data folder, master key, pairing code
//	acorn serve    run the server
//	acorn pair     make a new pairing code for an app
//	acorn backup   make a backup, or list them
//	acorn restore  go back to a backup
//	acorn update   install the newest release
//	acorn doctor   check that this machine is ready
//	acorn meetings set up, show or remove the program that joins calls
//	acorn secret   run|list (inside a bot's shell)
//	acorn mcp-bridge  stdio ↔ HTTP MCP bridge for agents
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"acorn/internal/api"
	"acorn/internal/app"
	"acorn/internal/diag"
	"acorn/internal/sandbox"
	"acorn/internal/store"
	"acorn/internal/vault"
)

func main() {
	if filepath.Base(os.Args[0]) == "security" { // in the sandbox of a bot on macOS
		os.Exit(sandbox.Security(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	if len(os.Args) < 2 {
		usage(os.Stdout)
		return
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = cmdServe(os.Args[2:])
	case "setup":
		err = cmdSetup(os.Args[2:])
	case "backup":
		err = cmdBackup(os.Args[2:])
	case "restore":
		err = cmdRestore(os.Args[2:])
	case "pair":
		err = cmdPair(os.Args[2:])
	case "update":
		err = cmdUpdate(os.Args[2:])
	case "database":
		err = cmdDatabase(os.Args[2:])
	case "where":
		err = cmdWhere(os.Args[2:])
	case "doctor":
		err = cmdDoctor(os.Args[2:])
	case "meetings":
		err = cmdMeetings(os.Args[2:])
	case "mcp-bridge":
		err = cmdMCPBridge(os.Args[2:])
	case "hook":
		os.Exit(cmdHook(os.Args[2:], os.Stdin, os.Stderr))
	case "net-bridge": // in the sandbox of a bot whose internet is limited
		err = sandbox.Bridge(os.Args[2:])
	case "net-serve":
		err = sandbox.BridgeServe()
	case "secret":
		err = cmdSecret(os.Args[2:])
	case "version", "--version", "-v":
		fmt.Println("acorn", api.Version)
	case "help", "--help", "-h":
		usage(os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "acorn: unknown command %q\n\n", os.Args[1])
		usage(os.Stderr)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "\n✗ "+err.Error())
		os.Exit(1)
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `Acorn: a home for your AI bots.

Usage:
  acorn setup     Set up this computer (run this first)
  acorn serve     Start the server
  acorn pair      Show a new code to connect an app
  acorn backup    Make a backup, or list the backups (--list)
  acorn restore   Go back to a backup (a file or its name)
  acorn update    Install the newest version (--check only looks)
  acorn doctor    Check that everything is ready
  acorn meetings  Set up the program that joins calls (setup, status, remove)
  acorn version   Show the version

Inside a bot's shell:
  acorn secret list                              Secrets this bot may use
  acorn secret run --env VAR=NAME -- <command>   Run a command with secrets
  acorn mcp-bridge --url URL [--header "K: V"]   Bridge stdio MCP to HTTP

Common flags:
  --data <folder>   Where Acorn keeps its data (default ~/.acorn, or $ACORN_DATA)
  --addr <address>  Where the server listens (default :7777, or $ACORN_ADDR)
  --domain <name>   Serve https for this name on ports 443 and 80 ($ACORN_DOMAIN)
The server remembers the address, so other commands need no flags.
`)
}

type common struct {
	fs     *flag.FlagSet
	data   string
	addr   string
	url    string
	domain string
}

func (c *common) register(fs *flag.FlagSet) {
	c.fs = fs
	fs.StringVar(&c.data, "data", envOr("ACORN_DATA", defaultDataDir()), "data folder")
	fs.StringVar(&c.addr, "addr", envOr("ACORN_ADDR", ":7777"), "listen address")
	fs.StringVar(&c.url, "url", os.Getenv("ACORN_PUBLIC_URL"), "address apps use to reach this server (for pairing and OAuth)")
	fs.StringVar(&c.domain, "domain", os.Getenv("ACORN_DOMAIN"), "serve https for this name, with a certificate from Let's Encrypt")
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func defaultDataDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ".acorn"
	}
	return filepath.Join(home, ".acorn")
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func notSetUp(data string) error {
	return fmt.Errorf("Acorn is not set up in %s yet.\n  Run: acorn setup --data %s", data, data)
}

func loadKey(data string) (*vault.AESGCM, error) {
	key, err := app.LoadMasterKey(data)
	if errors.Is(err, os.ErrNotExist) {
		return nil, notSetUp(data)
	}
	return key, err
}

// openStore opens the database for a command that runs beside the server.
// Only the server brings an older database up to date: a command that did it
// would take it away from a server of the version before.
func openStore(ctx context.Context, data string) (*store.Store, error) {
	st, err := store.OpenExisting(ctx, app.DBPath(data), nil)
	if errors.Is(err, os.ErrNotExist) {
		return nil, notSetUp(data)
	}
	if err != nil {
		return nil, err
	}
	v, err := st.SchemaVersion(ctx)
	if err == nil && v != store.SchemaLatest() {
		err = fmt.Errorf("this is Acorn %s, and the database is from another version. Restart the server, then try again", api.Version)
	}
	if err != nil {
		st.Close()
		return nil, err
	}
	return st, nil
}

// openServer builds the app with every service (agents, providers, gateway,
// sandbox).
func openServer(ctx context.Context, c common, logs *diag.Logs, log *slog.Logger) (*app.App, error) {
	sealer, err := loadKey(c.data)
	if err != nil {
		return nil, err
	}
	return app.New(ctx, app.Options{DataDir: c.data, Addr: c.addr, PublicURL: c.url, Domain: c.domain, Sealer: sealer, Log: log, Logs: logs,
		Full: true, Hosted: os.Getenv("ACORN_HOSTED") == "1", AgentHome: os.Getenv("ACORN_AGENT_HOME"), RegistryURL: os.Getenv("ACORN_REGISTRY_URL"),
		SandboxMode: sandbox.Mode(os.Getenv("ACORN_SANDBOX")), SandboxShowHome: strings.EqualFold(os.Getenv("ACORN_SANDBOX_HOME"), "show"),
		SandboxHomeAllow:  filepath.SplitList(os.Getenv("ACORN_SANDBOX_HOME_ALLOW")),
		SandboxShowDocker: os.Getenv("ACORN_SANDBOX_DOCKER") == "show"})
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	var c common
	c.register(fs)
	verbose := fs.Bool("verbose", false, "log more")
	fs.Parse(args)
	if err := c.resolve(); err != nil {
		return err
	}
	if err := becomeOwner(c.data, false); err != nil {
		return err
	}
	level := slog.LevelInfo
	if *verbose {
		level = slog.LevelDebug
	}
	logs, log := diag.NewLogs(os.Stderr, level)
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if !isDir(c.data) {
		if _, err := loadKey(c.data); err != nil {
			return err
		}
		if err := os.MkdirAll(c.data, 0o700); err != nil {
			return err
		}
	}
	lock, err := lockData(c.data)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := app.ApplyRestore(ctx, c.data, log); err != nil {
		return err
	}
	a, err := openServer(ctx, c, logs, log)
	if err != nil {
		return err
	}
	defer a.Close()
	if err := c.savePlace(); err != nil {
		log.Warn("acorn: cannot save the address of the server", "err", err)
	}
	fmt.Printf("🌰 Acorn %s is running.\n   Listening on %s, data in %s\n   Connect an app with a code from: acorn pair\n   Stop with Ctrl-C.\n\n",
		api.Version, displayAddr(c.addr), c.data)
	if err := a.Run(ctx); errors.Is(err, app.ErrRestart) {
		_ = a.Close()
		stop()
		return startAgain(log)
	} else if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return fmt.Errorf("%v\n  Another program (maybe another Acorn) uses this port. Stop it, or use --addr :7778", err)
		}
		return err
	}
	fmt.Println("\nAcorn stopped. Your bots will continue where they left off next time.")
	return nil
}

func displayAddr(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return "http://localhost" + addr
	}
	return "http://" + addr
}
