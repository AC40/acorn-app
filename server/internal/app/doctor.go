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

// MachineChecks are the checks of "acorn doctor", for a data folder whose
// server may not run.
func MachineChecks(dataDir, addr string) []doctor.Probe {
	return slices.Concat([]doctor.Probe{doctor.DataDir(dataDir), keyCheck(dataDir),
		{ID: "database", Name: "Database", Run: func(ctx context.Context) doctor.Check {
			st, err := store.OpenExisting(ctx, DBPath(dataDir), nil)
			if errors.Is(err, os.ErrNotExist) {
				return doctor.Check{State: doctor.Warn, Message: "not there yet", Hint: "Acorn makes it when it starts."}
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
				return doctor.Check{State: doctor.Fail, Message: err.Error(), Hint: "The server does not start like this. Run the installer again; it says what is missing."}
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
			return doctor.Check{State: doctor.Warn, Message: fmt.Sprintf("has the form %d, and this version of Acorn makes it %d", schema, known), Hint: "Restart the server."}
		case schema > known:
			return doctor.Check{State: doctor.Fail, Message: fmt.Sprintf("comes from a newer Acorn (form %d, this one knows %d)", schema, known), Hint: "Install the newest version.", Command: "acorn update"}
		}
		bots, err = st.Bots(ctx)
	}
	if err != nil {
		return doctor.Check{State: doctor.Fail, Message: "The database does not open: " + err.Error(), Hint: "Go back to a backup.", Command: "acorn restore"}
	}
	n := fmt.Sprintf("%d bots", len(bots))
	if len(bots) == 1 {
		n = "1 bot"
	}
	return doctor.Check{State: doctor.OK, Message: fmt.Sprintf("answers, with %s (form %d)", n, schema)}
}

// newDoctor checks the running server: the machine, and what bots need.
func (a *App) newDoctor() *doctor.Service {
	dir := a.Opts.DataDir
	probes := []doctor.Probe{doctor.DataDir(dir), keyCheck(dir),
		{ID: "database", Name: "Database", Run: func(ctx context.Context) doctor.Check { return databaseCheck(ctx, a.Store, nil) }},
		doctor.Disk(dir),
		{ID: "brains", Name: "Brains", Run: func(ctx context.Context) doctor.Check { return brainCheck(ctx, a.API.Agents, a.API.Providers) }}}
	probes = append(probes, doctor.Probe{ID: "sandbox", Name: "Sandbox", Run: func(context.Context) doctor.Check { return boxCheck(a.Sandbox) }},
		limitsCheck, doctor.Probe{ID: "backups", Name: "Backups", Run: a.backupCheck},
		doctor.Probe{ID: "copies", Name: "Copies in another place", Run: a.copyCheck})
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
	keys, err := pr.List(ctx)
	for _, p := range keys {
		if p.Configured && domain.ProviderPurpose(p.Kind) == domain.PurposeBrain {
			ready = append(ready, p.Name)
		}
	}
	if err != nil && len(ready) == 0 {
		return doctor.Check{State: doctor.Warn, Message: "The agents and models are not known: " + err.Error()}
	}
	c := doctor.Check{State: doctor.OK, Message: "ready: " + strings.Join(ready, ", ")}
	if len(ready) == 0 {
		c = doctor.Check{State: doctor.Fail, Message: "No agent or model is ready, so bots cannot answer", Hint: "Install an agent and sign in, or add an API key.", Page: doctor.PageAgents}
	}
	if len(waiting) > 0 {
		if c.State == doctor.OK {
			c.State = doctor.Warn
			c.Hint, c.Page = "Sign in again, or remove what you do not use.", doctor.PageAgents
		}
		c.Message += "; needs a sign-in: " + strings.Join(waiting, ", ")
	}
	return c
}

func boxCheck(sb *sandbox.Sandbox) doctor.Check {
	c := sandboxCheck(sb.Active(), sb.Missing(), sb.Reason(), goruntime.GOOS)
	if sb.Active() && !sb.CanLimitNet() {
		c = doctor.Check{State: doctor.Warn, Message: "A list of websites does not hold for the commands of bots: " + sb.NetReason(), Hint: "Everything else in the sandbox works. Without a list for a bot you need nothing."}
	}
	return c
}

func sandboxCheck(active, missing bool, reason, goos string) doctor.Check {
	switch {
	case active:
		return doctor.Check{State: doctor.OK, Message: "Bots cannot read the data of Acorn or your home folder"}
	case goos != "linux" && goos != "darwin":
		return doctor.Check{State: doctor.Warn, Message: "There is no sandbox on this system", Hint: "Bots with the shell can read what the user of the server can read. A Linux or a Mac server keeps them apart."}
	}
	c := doctor.Check{State: doctor.Warn, Message: "Bots run without a sandbox: " + reason, Hint: "They can read the data folder of Acorn. After a change, start Acorn again."}
	if missing {
		c.Command = "sudo apt-get install bubblewrap"
	}
	return c
}

// limitsCheck says how the limits of the bots are held. Both ways work.
var limitsCheck = doctor.Probe{ID: "limits", Name: "Limits of the bots", Run: func(context.Context) doctor.Check {
	if err := botlimits.Check(); err != nil {
		return doctor.Check{State: doctor.OK, Message: "Acorn looks at the programs of the bots every two seconds (no systemd: " + err.Error() + ")"}
	}
	return doctor.Check{State: doctor.OK, Message: "systemd holds them"}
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
		return doctor.Check{State: doctor.Fail, Message: "The last backup did not work: " + last.Message, Page: doctor.PageBackups}
	}
	if o.Settings.Every == backup.EveryOff {
		return doctor.Check{State: doctor.Warn, Message: "Automatic backups are off", Hint: "Turn them on, so that you can go back after a mistake.", Page: doctor.PageBackups}
	}
	if len(o.Backups) == 0 {
		return doctor.Check{State: doctor.OK, Message: "automatic, and the first one is still to come"}
	}
	return doctor.Check{State: doctor.OK, Message: "automatic, the newest is of " + a.clock(ctx, o.Backups[0].CreatedAt)}
}

func (a *App) copyCheck(ctx context.Context) doctor.Check {
	o, err := a.Backups.OffsiteStatus(ctx)
	if err != nil {
		return doctor.Check{State: doctor.Warn, Message: err.Error()}
	}
	switch o.State {
	case backup.OffsiteOff:
		return doctor.Check{State: doctor.Warn, Message: "Backups are only on this server's disk", Hint: "If the disk breaks, they are gone, too. Copy them to another place.", Page: doctor.PageCopies}
	case backup.OffsiteFailed, backup.OffsiteLate:
		return doctor.Check{State: doctor.Fail, Message: o.Message, Hint: o.Hint, Page: doctor.PageCopies}
	case backup.OffsiteWaiting:
		return doctor.Check{State: doctor.OK, Message: "on, and the first copy is still to come"}
	}
	return doctor.Check{State: doctor.OK, Message: "the last one was made on " + a.clock(ctx, *o.LastOK)}
}

// clock says a moment as the user's clock shows it.
func (a *App) clock(ctx context.Context, t time.Time) string {
	return t.In(usertz.Location(ctx, a.Store)).Format("January 2, 15:04")
}
