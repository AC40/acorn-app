package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"acorn/internal/app"
	"acorn/internal/backup"
	"acorn/internal/domain"
)

// startAgain replaces this process with a new one of the same program. It
// keeps its process id, so a service manager sees no stop, and nothing of
// the old server can write into the restored data.
func startAgain(log *slog.Logger) error {
	log.Info("acorn: starting again")
	exe := "/proc/self/exe" // also right when the program was replaced by an update
	if _, err := os.Stat(exe); err != nil {
		if exe, err = os.Executable(); err != nil {
			return fmt.Errorf("start the server again to finish the restore: %w", err)
		}
	}
	return fmt.Errorf("start the server again to finish the restore: %w", syscall.Exec(exe, os.Args, os.Environ()))
}

func cmdBackup(args []string) error {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	var c common
	c.register(fs)
	list := fs.Bool("list", false, "list the backups and make none")
	lockTo := fs.String("locked-to", "", "write the backup only to this file, locked with the password in --password-file")
	pwFile := fs.String("password-file", "", "a private file with the password for --locked-to")
	fs.Parse(args)
	password, err := passwordFrom(*pwFile)
	if err != nil {
		return err
	}
	if (*lockTo == "") != (password == "") {
		return fmt.Errorf("--locked-to and --password-file belong together")
	}
	if err := c.resolve(); err != nil {
		return err
	}
	ctx := context.Background()
	a, err := openApp(ctx, c, quietLog())
	if err != nil {
		return err
	}
	defer a.Close()
	if !*list {
		fmt.Println("Making a backup…")
		b, err := a.Backups.Make(ctx)
		if err != nil {
			return explain(err)
		}
		p, _ := a.Backups.Path(b.ID)
		if *lockTo != "" {
			// Only the locked copy stays.
			err := backup.LockTo(p, expandHome(*lockTo), password)
			if derr := a.Backups.Delete(b.ID); err == nil {
				err = derr
			}
			if err != nil {
				return explain(err)
			}
			fmt.Printf("  ✓ %s (locked with the password)\n", expandHome(*lockTo))
			return nil
		}
		fmt.Printf("  ✓ %s\n    It holds everything: chats, files, and the key to your secrets. Keep it private.\n", p)
		return nil
	}
	bs, err := a.Backups.List()
	if err != nil {
		return err
	}
	if len(bs) == 0 {
		fmt.Println("There are no backups yet.")
	}
	for _, b := range bs {
		fmt.Printf("  %-32s %s  %8.1f MB  %s\n", b.ID, b.CreatedAt.Local().Format("2006-01-02 15:04"), float64(b.Size)/(1<<20), b.Kind)
	}
	return nil
}

func cmdRestore(args []string) error {
	fs := flag.NewFlagSet("restore", flag.ExitOnError)
	var c common
	c.register(fs)
	yes := fs.Bool("yes", false, "do not ask")
	pwFile := fs.String("password-file", "", "a private file with the password of a locked backup")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: acorn restore [--data <folder>] [--yes] <file, or a name from acorn backup --list>")
		fs.PrintDefaults()
	}
	fs.Parse(args)
	password, err := passwordFrom(*pwFile)
	if err != nil {
		return err
	}
	if err := c.resolve(); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return fmt.Errorf("name the backup to go back to")
	}
	file := expandHome(fs.Arg(0))
	if _, err := os.Stat(file); err != nil {
		file = filepath.Join(c.data, backup.Folder, fs.Arg(0)+backup.FileExt)
		if _, err := os.Stat(file); err != nil {
			return fmt.Errorf("there is no backup %q (acorn backup --list shows them)", fs.Arg(0))
		}
	}
	if err := os.MkdirAll(c.data, 0o700); err != nil {
		return err
	}
	ctx := context.Background()
	file, clean, err := unlocked(c.data, file, password)
	if err != nil {
		return err
	}
	defer clean()
	m, err := backup.ReadFile(file)
	if err != nil {
		return explain(err)
	}
	fmt.Printf("\nThis backup of “%s” is from %s: %d bots, %d messages, %d routines, %d secrets.\n", m.ServerName,
		m.CreatedAt.Local().Format("2 January 2006, 15:04"), m.Totals.Bots, m.Totals.Messages, m.Totals.Routines, m.Totals.Secrets)
	fmt.Printf("It replaces everything in %s. A safety copy of what is there now is made first.\n", c.data)
	if !*yes {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return fmt.Errorf("add --yes to go on without a question")
		}
		if strings.ToLower(ask("Type restore to go on: ", "")) != "restore" {
			return fmt.Errorf("nothing was changed")
		}
	}
	err = backup.Prepare(ctx, backup.PrepareOptions{DataDir: c.data, File: file,
		ID: strings.TrimSuffix(filepath.Base(file), backup.FileExt), By: "acorn restore", Now: domain.Now()})
	if err != nil {
		return explain(err)
	}
	if serverRuns(c.addr) {
		fmt.Printf("\n  ✓ The backup is ready. Restart the server now, and it goes in:\n      %s\n", restartHint(c.data))
		return nil
	}
	if err := app.ApplyRestore(ctx, c.data, quietLog()); err != nil {
		return err
	}
	o := backup.LastRestore(c.data)
	if o == nil || !o.OK {
		msg := "the restore did not go in"
		if o != nil {
			msg = o.Message
		}
		return fmt.Errorf("%s", msg)
	}
	fmt.Printf("\n  ✓ Restored. Start the server:\n      %s\n", restartHint(c.data))
	return nil
}

// restartHint is the command that starts the server again, as it was installed.
func restartHint(data string) string {
	if _, err := os.Stat("/etc/systemd/system/acorn.service"); err == nil && data == systemData {
		return "sudo systemctl restart acorn"
	}
	if cmd := restartCommand(); cmd != nil {
		return strings.Join(cmd, " ")
	}
	return "acorn serve"
}

// unlocked takes the password off a locked backup, into a file that clean
// removes.
func unlocked(dataDir, file, password string) (string, func(), error) {
	none := func() {}
	f, err := os.Open(file)
	if err != nil {
		return "", none, err
	}
	defer f.Close()
	if !backup.IsLocked(f) {
		return file, none, nil
	}
	if password == "" {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return "", none, fmt.Errorf("this backup is locked with a password; run the command in a terminal, or use --password-file")
		}
		fmt.Print("Password of the backup: ")
		pw, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err != nil {
			return "", none, err
		}
		password = string(pw)
	}
	dir, err := os.MkdirTemp(dataDir, ".unlock-") // 0700
	if err != nil {
		return "", none, err
	}
	clean := func() { os.RemoveAll(dir) }
	out := filepath.Join(dir, filepath.Base(file))
	if err := backup.Unlock(f, out, password); err != nil {
		clean()
		return "", none, explain(err)
	}
	return out, clean, nil
}

// passwordFrom reads a password from a file that only its owner can read
// ("" for no file).
func passwordFrom(file string) (string, error) {
	if file == "" {
		return "", nil
	}
	file = expandHome(file)
	fi, err := os.Stat(file)
	if err != nil {
		return "", err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("others can read %s; run: chmod 600 %s", file, file)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	p := strings.TrimRight(string(b), "\r\n")
	if p == "" {
		return "", fmt.Errorf("%s is empty", file)
	}
	return p, nil
}

func explain(err error) error {
	if p, ok := err.(*backup.Problem); ok {
		return fmt.Errorf("%s\n  %s", p.Message, p.Hint)
	}
	return err
}

func serverRuns(addr string) bool {
	c := http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get("http://127.0.0.1:" + port(addr) + "/api/info")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true
}

func quietLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
}
