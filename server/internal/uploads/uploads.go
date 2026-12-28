package uploads

import (
	"context"
	"io"
	"mime"
	"path"
	"strings"
	"unicode"

	"acorn/internal/domain"
	"acorn/internal/files"
	"acorn/internal/store"
)

type Box struct {
	Store *store.Store
	Files *files.Manager
}

func (b Box) Keep(ctx context.Context, name, mimeType string, src io.Reader, max int64) (domain.Upload, error) {
	up, err := b.Files.SaveUpload(CleanName(name), src, max)
	if err != nil {
		return domain.Upload{}, err
	}
	if t, _, err := mime.ParseMediaType(mimeType); err == nil && t != "application/octet-stream" {
		up.MimeType = t
	}
	if err := b.Store.CreateUpload(ctx, up); err != nil {
		_ = b.Files.DropUpload(up.ID)
		return domain.Upload{}, err
	}
	return up, nil
}

func (b Box) DropUnused(ctx context.Context, ids ...string) (first error) {
	for _, id := range ids {
		p, err := b.Store.DropUnusedUpload(ctx, id)
		if err == nil && p != "" {
			err = b.Files.DropUpload(id)
		}
		if first == nil {
			first = err
		}
	}
	return first
}

const (
	maxLetters = 80
	maxBytes   = 255
)

func CleanName(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, name))
	if rs := []rune(name); len(rs) > maxLetters || len(name) > maxBytes {
		ext := path.Ext(name)
		if len(ext) > 12 {
			ext = ""
		}
		stem := rs[:min(len(rs), maxLetters)-len(ext)]
		for len(string(stem))+len(ext) > maxBytes {
			stem = stem[:len(stem)-1]
		}
		name = string(stem) + ext
	}
	if strings.Trim(name, ". /") == "" {
		return "file"
	}
	return name
}
