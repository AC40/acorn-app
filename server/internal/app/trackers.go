package app

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"acorn/internal/store"
)

const trackerDir = "trackers"

func (a *App) exportTrackers(ctx context.Context) error {
	ts, err := a.Store.Trackers(ctx)
	if err != nil {
		return err
	}
	saved := map[string][]string{}
	for _, t := range ts {
		path, err := a.exportTracker(ctx, t)
		if err != nil {
			return fmt.Errorf("tracker %s: %w", t.ID, err)
		}
		if err := a.Store.DeleteTracker(ctx, t.ID); err != nil {
			return err
		}
		saved[t.BotID] = append(saved[t.BotID], fmt.Sprintf("“%s” is now %s", t.Title, path))
	}
	for bot, lines := range saved {
		if _, err := a.Notify.Notify(ctx, bot, "Your trackers are files now",
			"Acorn no longer has trackers on pages. The files are in the files of this bot, and it can read and change them there: "+strings.Join(lines, ", ")+".", nil); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) exportTracker(ctx context.Context, t store.Tracker) (path string, err error) {
	bot, err := a.Store.Bot(ctx, t.BotID)
	if err != nil {
		return "", err
	}
	page, err := a.Store.Page(ctx, t.PageID)
	if err != nil {
		return "", err
	}
	home, err := a.Files.EnsureHome(bot.Handle)
	if err != nil {
		return "", err
	}
	var text bytes.Buffer
	if err := csv.NewWriter(&text).WriteAll(t.Table); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err := root.MkdirAll(trackerDir, 0o755); err != nil {
		return "", err
	}
	for n := 1; ; n++ {
		path = trackerDir + "/" + page.Name + "-" + t.Name
		if n > 1 {
			path += fmt.Sprintf("-%d", n)
		}
		path += ".csv"
		f, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(text.Bytes())
		return path, errors.Join(err, f.Close())
	}
}
