package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/term"

	"acorn/internal/app"
	"acorn/internal/backup"
	"acorn/internal/events"
	"acorn/internal/store"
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
	if *list {
		if err := becomeOwner(c.data, false); err != nil {
			return err
		}
		return listBackups(c.data)
	}
	dst, err := filepath.Abs(expandHome(*lockTo))
	if err != nil {
		return err
	}
	var out *os.File
	if *lockTo != "" && os.Geteuid() == 0 {
		// The owner of the data may not write where root can.
		if out, err = os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600); err != nil {
			return err
		}
		defer out.Close()
	}
	if err := becomeOwner(c.data, false); err != nil {
		return err
	}
	p, err := makeBackup(context.Background(), c.data)
	if err != nil {
		return explain(err)
	}
	if *lockTo == "" {
		fmt.Printf("  ✓ %s\n    It holds everything: chats, files, and the key to your secrets. Keep it private.\n", p)
		return nil
	}
	if out != nil {
		if err = backup.LockInto(p, out, password); err != nil {
			fmt.Fprintf(os.Stderr, "%s is not complete. Delete it.\n", dst)
		}
	} else {
		err = backup.LockTo(p, dst, password)
	}
	// Only the locked copy stays.
	if err := errors.Join(err, os.Remove(p)); err != nil {
		return explain(err)
	}
	fmt.Printf("  ✓ %s (locked with the password)\n", dst)
	return nil
}

// makeBackup returns the path of a new backup. It works with a database of
// any version: the installer makes one of the server that it replaces.
func makeBackup(ctx context.Context, data string) (string, error) {
	if _, err := loadKey(data); err != nil {
		return "", err
	}
	st, err := store.OpenExisting(ctx, app.DBPath(data), nil)
	if err != nil {
		return "", err
	}
	defer st.Close()
	fmt.Println("Making a backup…")
	s := backup.New(app.BackupOptions(st, events.NewBus(1), data, quietLog()))
	b, err := s.Make(ctx)
	if err != nil {
		return "", err
	}
	return s.Path(b.ID)
}

func listBackups(data string) error {
	bs, err := backup.New(backup.Options{DataDir: data}).List()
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
	if fs.NArg() != 1 {
		fs.Usage()
		return fmt.Errorf("name the backup to go back to")
	}
	if err := c.resolve(); err != nil {
		return err
	}
	service := findService(c.data)
	// The file is opened as the caller, who may read more than the server does.
	file, err := filepath.Abs(expandHome(fs.Arg(0)))
	if err != nil {
		return err
	}
	f, ferr := os.Open(file)
	if err := becomeOwner(c.data, false); err != nil {
		return err
	}
	if ferr != nil {
		// The name of a backup of this server. Its user can put a link there,
		// so root must not be the one who follows it.
		if f, err = os.Open(filepath.Join(c.data, backup.Folder, fs.Arg(0)+backup.FileExt)); err != nil {
			if !os.IsNotExist(ferr) {
				return ferr
			}
			return fmt.Errorf("there is no backup %q (acorn backup --list shows them)", fs.Arg(0))
		}
	}
	defer f.Close()
	if err := os.MkdirAll(c.data, 0o700); err != nil {
		return err
	}
	ctx := context.Background()
	file, clean, err := unlocked(c.data, f, password)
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
		ID: strings.TrimSuffix(filepath.Base(file), backup.FileExt)})
	if err != nil {
		return explain(err)
	}
	waits, err := applyRestore(ctx, c.data)
	if err != nil {
		return err
	}
	if waits {
		fmt.Printf("\n  ✓ The backup is ready. Restart the server now, and it goes in:\n      %s\n", service.restartHint())
		return nil
	}
	fmt.Printf("\n  ✓ Restored. Start the server:\n      %s\n", service.restartHint())
	return nil
}

// applyRestore puts the prepared backup in place, or leaves that to the
// server when one runs: it does so when it starts.
func applyRestore(ctx context.Context, data string) (waits bool, err error) {
	lock, err := lockData(data)
	if errors.Is(err, errServerRuns) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer lock.Close()
	if err := app.ApplyRestore(ctx, data, quietLog()); err != nil {
		return false, err
	}
	switch o := backup.LastRestore(data); {
	case o == nil:
		return false, errors.New("the restore did not go in")
	case !o.OK:
		return false, errors.New(o.Message)
	}
	return false, nil
}

// unlocked returns the path of a backup that this process can open as often
// as it needs. A locked one, or one that only the caller could open, becomes
// a private copy, which clean removes.
func unlocked(dataDir string, f *os.File, password string) (file string, clean func(), err error) {
	locked := backup.IsLocked(f)
	if !locked {
		if again, err := os.Open(f.Name()); err == nil {
			again.Close()
			return f.Name(), func() {}, nil
		}
	} else if password == "" {
		if password, err = askPassword(); err != nil {
			return "", nil, err
		}
	}
	dir, err := os.MkdirTemp(dataDir, ".unlock-") // 0700
	if err != nil {
		return "", nil, err
	}
	clean = func() { os.RemoveAll(dir) }
	file = filepath.Join(dir, filepath.Base(f.Name()))
	if locked {
		err = backup.UnlockTo(f, file, password)
	} else {
		err = copyTo(file, f)
	}
	if err != nil {
		clean()
		return "", nil, explain(err)
	}
	return file, clean, nil
}

func askPassword() (string, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", fmt.Errorf("this backup is locked with a password; run the command in a terminal, or use --password-file")
	}
	fmt.Print("Password of the backup: ")
	pw, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	return string(pw), err
}

func copyTo(file string, from io.Reader) error {
	w, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, from)
	return errors.Join(err, w.Close())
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
	if p, ok := errors.AsType[*backup.Problem](err); ok {
		return fmt.Errorf("%s\n  %s", p.Message, p.Hint)
	}
	return err
}

func quietLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
}
