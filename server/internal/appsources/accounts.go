package appsources

import (
	"context"

	"acorn/internal/appevents"
)

type Options struct {
	Folders []string `json:"folders,omitempty"`
}

func (s *Service) Options(ctx context.Context, accountID string) (Options, error) {
	var o Options
	a, err := s.Store.EventAccount(ctx, accountID)
	if err != nil {
		return o, err
	}
	if a.Source == appevents.Email {
		o.Folders, err = s.Mail.MailFolders(ctx, a.ID)
	}
	return o, err
}

func (s *Service) AccountName(ctx context.Context, id string) string {
	a, err := s.Store.EventAccount(ctx, id)
	if err != nil {
		return ""
	}
	return a.Name
}
