package app

import (
	"log/slog"

	"acorn/internal/linkpreview"
)

func (a *App) linkPreviews(dir string, log *slog.Logger) *linkpreview.Service {
	l := linkpreview.New(a.Store, dir, log)
	l.Public = a.Engine.LinkIsPublic
	return l
}
