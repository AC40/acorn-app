package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"acorn/internal/api"
	"acorn/internal/backup"
	"acorn/internal/botlimits"
	"acorn/internal/doctor"
	"acorn/internal/domain"
	"acorn/internal/sandbox"
	"acorn/internal/store"
	"acorn/internal/usertz"
	"acorn/internal/vault"
)

func MachineChecks(dataDir, addr string) []doctor.Probe {
	return slices.Concat([]doctor.Probe{doctor.DataDir(dataDir), keyCheck(dataDir),
		{ID: "database", Name: "Database", Run: func(ctx context.Context) doctor.Check {
			st, err := store.OpenExisting(ctx, DBPath(dataDir), nil)
			if errors.Is(err, os.ErrNotExist) {
				return doctor.Check{State: doctor.Warn, Message: "Not created yet", Hint: "Created automatically on first start."}
			}
			if err != nil {
				return databaseCheck(ctx, nil, err)
			}
			defer st.Close()
			return databaseCheck(ctx, st, nil)
		}}, {ID: "sandbox", Name: "Sandbox", Run: func(context.Context) doctor.Check {
			home, err := serverHome()
			if err != nil {
				return doctor.Check{State: doctor.Fail, Message: err.Error(), Hint: "Start the server with HOME set."}
			}
			exe, _ := os.Executable()
			sb, err := sandbox.New(sandbox.Config{Mode: sandbox.Mode(os.Getenv("ACORN_SANDBOX")), DataDir: dataDir, HostHome: home, Helper: exe, Log: slog.New(slog.DiscardHandler)})
			if err != nil {
				return doctor.Check{State: doctor.Fail, Message: err.Error(), Hint: "Server can’t start in this state. Re-run the installer to see what’s missing."}
			}
			return boxCheck(sb)
		}}, limitsCheck},
		doctor.Tools(), []doctor.Probe{doctor.Port(addr), doctor.Disk(dataDir)})
}

func keyCheck(dataDir string) doctor.Probe {
	file := filepath.Join(dataDir, MasterKeyFile)
	if os.Getenv(vault.EnvMasterKey) != "" {
		file = ""
	}
	return doctor.MasterKey(file, func() error { _, err := LoadMasterKey(dataDir); return err })
}

func databaseCheck(ctx context.Context, st *store.Store, err error) doctor.Check {
	var bots []domain.Bot
	var schema int
	if err == nil {
		schema, err = st.SchemaVersion(ctx)
	}
	if err == nil {
		switch known := store.SchemaLatest(); {
		case schema < known:
			return doctor.Check{State: doctor.Warn, Message: fmt.Sprintf("Schema v%d (this version upgrades to v%d)", schema, known), Hint: "Restart the server."}
		case schema > known:
			return doctor.Check{State: doctor.Fail, Message: fmt.Sprintf("Schema v%d is newer than supported (v%d)", schema, known), Hint: "Update Acorn to the latest version.", Command: "acorn update"}
		}
		bots, err = st.Bots(ctx)
	}
	if err != nil {
		return doctor.Check{State: doctor.Fail, Message: "Can’t open database: " + err.Error(), Hint: "Restore from a backup.", Command: "acorn restore"}
	}
	n := fmt.Sprintf("%d bots", len(bots))
	if len(bots) == 1 {
		n = "1 bot"
	}
	return doctor.Check{State: doctor.OK, Message: fmt.Sprintf("OK · %s (schema v%d)", n, schema)}
}

func (a *App) newDoctor() *doctor.Service {
	dir := a.Opts.DataDir
	probes := []doctor.Probe{doctor.DataDir(dir), keyCheck(dir),
		{ID: "database", Name: "Database", Run: func(ctx context.Context) doctor.Check { return databaseCheck(ctx, a.Store, nil) }},
		doctor.Disk(dir),
		{ID: "brains", Name: "Brains", Run: func(ctx context.Context) doctor.Check { return brainCheck(ctx, a.API.Agents, a.API.Providers) }}}
	probes = append(probes, doctor.Probe{ID: "sandbox", Name: "Sandbox", Run: func(context.Context) doctor.Check { return boxCheck(a.Sandbox) }},
		limitsCheck, doctor.Probe{ID: "backups", Name: "Backups", Run: a.backupCheck},
		doctor.Probe{ID: "copies", Name: "Offsite backups", Run: a.copyCheck})
	return &doctor.Service{Probes: append(probes, doctor.Tools()...)}
}

func brainCheck(ctx context.Context, ag api.AgentService, pr api.ProviderService) doctor.Check {
	var ready, waiting []string
	for _, i := range ag.List(ctx) {
		if i.Installed && i.Ready {
			ready = append(ready, i.Name)
		} else if i.Installed && i.Auth == "required" {
			waiting = append(waiting, i.Name)
		}
	}
	keys, err := askedEndpoints(ctx, pr)
	var broken []string
	for _, p := range keys {
		switch {
		case !p.Configured || domain.ProviderPurpose(p.Kind) != domain.PurposeBrain:
		case domain.OwnEndpoint(p.Kind) && p.LastError != nil:
			broken = append(broken, p.Name+" ("+domain.Truncate(*p.LastError, 160)+")")
		default:
			ready = append(ready, p.Name)
		}
	}
	if err != nil && len(ready) == 0 {
		return doctor.Check{State: doctor.Warn, Message: "Can’t check agents and models: " + err.Error()}
	}
	c := doctor.Check{State: doctor.OK, Message: "Ready: " + strings.Join(ready, ", ")}
	if len(ready) == 0 {
		c = doctor.Check{State: doctor.Fail, Message: "No agent or model is ready; bots can’t reply", Hint: "Install an agent and sign in, or add an API key.", Page: doctor.PageAgents}
	}
	if len(waiting) > 0 {
		if c.State == doctor.OK {
			c.State = doctor.Warn
			c.Hint, c.Page = "Sign in again or remove unused agents.", doctor.PageAgents
		}
		c.Message += "; sign-in required: " + strings.Join(waiting, ", ")
	}
	if len(broken) > 0 {
		if c.State == doctor.OK {
			c.State = doctor.Warn
			c.Hint, c.Page = "Check the URL, the key and the models of the endpoint.", doctor.PageAgents
		}
		c.Message += "; not working: " + strings.Join(broken, ", ")
	}
	return c
}

func askedEndpoints(ctx context.Context, pr api.ProviderService) ([]domain.ProviderInfo, error) {
	keys, err := pr.List(ctx)
	if err != nil {
		return keys, err
	}
	var wg sync.WaitGroup
	for _, p := range keys {
		if p.Configured && domain.OwnEndpoint(p.Kind) {
			wg.Go(func() { _, _ = pr.Models(ctx, p.ID) })
		}
	}
	wg.Wait()
	return pr.List(ctx)
}

func boxCheck(sb *sandbox.Sandbox) doctor.Check {
	c := sandboxCheck(sb.Active(), sb.Missing(), sb.Reason(), goruntime.GOOS)
	if sb.Active() && !sb.CanLimitNet() {
		c = doctor.Check{State: doctor.Warn, Message: "Domain allowlists don’t apply to shell commands: " + sb.NetReason(), Hint: "Other sandbox protections work. Only needed if you restrict bot websites."}
	}
	return c
}

func sandboxCheck(active, missing bool, reason, goos string) doctor.Check {
	switch {
	case active:
		return doctor.Check{State: doctor.OK, Message: "Active (Acorn data and home folder isolated)"}
	case goos != "linux" && goos != "darwin":
		return doctor.Check{State: doctor.Warn, Message: "Sandbox unavailable on this OS", Hint: "Shell commands run with server user permissions. Use Linux or macOS for sandboxing."}
	}
	c := doctor.Check{State: doctor.Warn, Message: "Running without sandbox: " + reason, Hint: "Bots can read Acorn’s data folder. Restart Acorn after fixing."}
	if missing {
		c.Command = "sudo apt-get install bubblewrap"
	}
	return c
}

var limitsCheck = doctor.Probe{ID: "limits", Name: "Bot limits", Run: func(context.Context) doctor.Check {
	if err := botlimits.Check(); err != nil {
		return doctor.Check{State: doctor.OK, Message: "Polling bot processes every 2s (no systemd: " + err.Error() + ")"}
	}
	return doctor.Check{State: doctor.OK, Message: "Enforced by systemd"}
}}

func (a *App) backupCheck(ctx context.Context) doctor.Check {
	o, err := a.Backups.Overview(ctx)
	if err != nil {
		return doctor.Check{State: doctor.Warn, Message: err.Error()}
	}
	last, err := a.Backups.LastBackup(ctx)
	if err != nil {
		return doctor.Check{State: doctor.Warn, Message: err.Error()}
	}
	if last != nil && !last.OK {
		return doctor.Check{State: doctor.Fail, Message: "Last backup failed: " + last.Message, Page: doctor.PageBackups}
	}
	if o.Settings.Every == backup.EveryOff {
		return doctor.Check{State: doctor.OK, Message: "automatic backups are off"}
	}
	if len(o.Backups) == 0 {
		return doctor.Check{State: doctor.OK, Message: "Enabled · first backup pending"}
	}
	return doctor.Check{State: doctor.OK, Message: "Enabled · latest: " + a.clock(ctx, o.Backups[0].CreatedAt)}
}

func (a *App) copyCheck(ctx context.Context) doctor.Check {
	o, err := a.Backups.OffsiteStatus(ctx)
	if err != nil {
		return doctor.Check{State: doctor.Warn, Message: err.Error()}
	}
	switch o.State {
	case backup.OffsiteOff:
		return doctor.Check{State: doctor.OK, Message: "not set up"}
	case backup.OffsiteFailed, backup.OffsiteLate:
		return doctor.Check{State: doctor.Fail, Message: o.Message, Hint: o.Hint, Page: doctor.PageCopies}
	case backup.OffsiteWaiting:
		return doctor.Check{State: doctor.OK, Message: "Enabled · first upload pending"}
	}
	return doctor.Check{State: doctor.OK, Message: "Last uploaded " + a.clock(ctx, *o.LastOK)}
}

func (a *App) clock(ctx context.Context, t time.Time) string {
	return t.In(usertz.Location(ctx, a.Store)).Format("January 2, 15:04")
}
