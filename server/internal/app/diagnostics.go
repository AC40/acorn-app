package app

import (
	"context"
	"fmt"
	"os"
	"os/user"
	goruntime "runtime"
	"slices"
	"strings"
	"time"

	"acorn/internal/api"
	"acorn/internal/diag"
	"acorn/internal/features"
	"acorn/internal/secrets"
)

// diagnostics is the text behind "Save Diagnostics…": how the server is, not
// what is on it. A new section goes into docs/PRIVACY.md first.
func (a *App) diagnostics(ctx context.Context) (string, error) {
	c, err := a.cleaner(ctx)
	if err != nil {
		return "", err
	}
	versions := []string{"Acorn " + api.Version + " on " + goruntime.GOOS + "/" + goruntime.GOARCH,
		"running for " + time.Since(a.started).Round(time.Minute).String()}

	var checks []string
	for _, k := range a.API.Doctor.Run(ctx) {
		checks = append(checks, fmt.Sprintf("%s: %s: %s", k.State, k.Name, c.Text(k.Message)))
	}

	var on []string
	off := features.Off(ctx, a.Store)
	for _, f := range features.All {
		state := "on"
		if slices.Contains(off, f) {
			state = "off"
		}
		on = append(on, f+": "+state)
	}

	counts, err := a.Store.Counts(ctx)
	if err != nil {
		return "", err
	}
	var numbers []string
	for _, n := range counts {
		numbers = append(numbers, fmt.Sprintf("%s: %d", n.Name, n.N))
	}
	return diag.Text([]diag.Section{{Title: "Server", Lines: versions}, {Title: "Checks", Lines: checks},
		{Title: "Features", Lines: []string{strings.Join(on, ", ")}}, {Title: "Counts", Lines: []string{strings.Join(numbers, ", ")}}}, a.Opts.Logs, c), nil
}

// cleaner knows the names and the secrets of this server. When it cannot read
// them there are no diagnostics: no pattern finds a plain name.
func (a *App) cleaner(ctx context.Context) (*diag.Cleaner, error) {
	names, err := a.Store.Names(ctx)
	if err != nil {
		return nil, err
	}
	add := func(ns ...string) { names = append(names, ns...) }
	if h, err := os.Hostname(); err == nil {
		short, _, _ := strings.Cut(h, ".")
		add(h, short)
	}
	// "root" is no name, and it is a word of many messages.
	if u, err := user.Current(); err == nil && u.Username != "root" && u.Username != "acorn" {
		add(u.Username)
	}
	server, err := a.Store.Setting(ctx, api.SettingServerName)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(server, "Acorn") {
		add(server)
	}
	scrub, err := secrets.Scrubber(ctx, a.Store)
	if err != nil {
		return nil, err
	}
	return diag.NewCleaner(scrub.String, names), nil
}
