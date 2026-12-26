package channels

import (
	"bytes"
	"context"

	"acorn/internal/domain"
	"acorn/internal/uploads"
)

// saveUpload stores a file that came in, so that a message can carry it.
func (s *Service) saveUpload(ctx context.Context, name, mimeType string, data []byte) (domain.AttachmentRef, error) {
	up, err := uploads.Box{Store: s.Store, Files: s.Files}.Keep(ctx, name, mimeType, bytes.NewReader(data), int64(len(data)))
	return up.AttachmentRef, err
}
