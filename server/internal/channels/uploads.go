package channels

import (
	"context"
	"encoding/json"
	"mime"
	"os"
	"path/filepath"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/files"
)

// saveUpload stores bytes as an upload (the same store POST /api/uploads
// uses), so they can be attached to a message.
func (s *Service) saveUpload(ctx context.Context, name, mimeType string, data []byte) (domain.AttachmentRef, error) {
	id := domain.NewID()
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "." || name == "/" || name == "" {
		name = "file"
	}
	dir := filepath.Join(s.Files.UploadsDir(), id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return domain.AttachmentRef{}, err
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		os.RemoveAll(dir)
		return domain.AttachmentRef{}, err
	}
	if mimeType == "" || mimeType == "application/octet-stream" {
		head := data
		if len(head) > 512 {
			head = head[:512]
		}
		mimeType = files.MimeType(name, head)
	}
	if parsed, _, err := mime.ParseMediaType(mimeType); err == nil {
		mimeType = parsed
	}
	ref := domain.AttachmentRef{ID: id, Name: name, MimeType: mimeType, Size: int64(len(data)), URL: "/api/uploads/" + id}
	if err := s.Store.CreateUpload(ctx, domain.Upload{AttachmentRef: ref, Path: p, CreatedAt: domain.Now()}); err != nil {
		os.RemoveAll(dir)
		return domain.AttachmentRef{}, err
	}
	return ref, nil
}

func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }
