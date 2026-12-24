package appsources

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"acorn/internal/appevents"
	"acorn/internal/domain"
	"acorn/internal/store"
)

// AccountInput connects an app.
type AccountInput struct {
	Source string `json:"source"`
	// Secret is the password or token; SecretID a stored secret instead.
	Secret   string `json:"secret"`
	SecretID string `json:"secretId"`
	// Mailbox. Host, port and user are only needed for unknown providers.
	Address string `json:"address"`
	User    string `json:"user"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
}

// Options are choices for the editor.
type Options struct {
	Repos   []string `json:"repos,omitempty"`
	Folders []string `json:"folders,omitempty"`
	Teams   []string `json:"teams,omitempty"`
	States  []string `json:"states,omitempty"`
	// Me is the user's own name in the app.
	Me string `json:"me,omitempty"`
}

// Connect signs in and stores the account. A sign-in to the same place
// replaces the old one, so its triggers go on with the new password.
func (s *Service) Connect(ctx context.Context, in AccountInput) (domain.EventAccount, error) {
	a := domain.EventAccount{ID: domain.NewID(), Source: in.Source, CreatedAt: s.Now()}
	if in.Source == appevents.Email {
		if s.Mail == nil {
			return a, errNoMail
		}
		return s.Mail.ConnectMail(ctx, in.Address, in.User, in.Secret, strings.TrimSpace(in.Host), in.Port)
	}
	secret := strings.TrimSpace(in.Secret)
	plain := secret
	if in.SecretID != "" {
		x, err := s.Store.Secret(ctx, in.SecretID)
		if err != nil {
			return a, invalid("The saved secret is not there any more.")
		}
		a.SecretID, a.Hint, secret = x.ID, x.Name, ""
		if plain, err = s.Store.EventAccountSecret(ctx, a); err != nil {
			return a, err
		}
	}
	if plain == "" {
		return a, invalid("Enter the key.")
	}
	switch in.Source {
	case appevents.GitHub:
		login, err := s.Client.GitHubUser(ctx, plain)
		if errors.Is(err, appevents.ErrSignIn) {
			return a, invalid("GitHub does not accept this token. It may be mistyped or expired.")
		} else if err != nil {
			return a, err
		}
		a.Name = login
	case appevents.Linear:
		info, err := s.Client.LinearInfo(ctx, plain)
		if errors.Is(err, appevents.ErrSignIn) {
			return a, invalid("Linear does not accept this key. It may be mistyped or removed.")
		} else if err != nil {
			return a, err
		}
		a.Name = strings.Trim(info.User+" · "+info.Workspace, " ·")
	default:
		return a, invalid("This app cannot be connected.")
	}
	if a.SecretID == "" {
		a.Hint = store.ValueHint(secret)
	}
	all, err := s.Store.EventAccounts(ctx)
	if err != nil {
		return a, err
	}
	for _, old := range all {
		if old.Source == a.Source && strings.EqualFold(old.Name, a.Name) && old.Host == a.Host && old.User == a.User {
			a.ID, a.CreatedAt = old.ID, old.CreatedAt
		}
	}
	return a, s.Store.SaveEventAccount(ctx, a, secret)
}

// Options asks the app for choices.
func (s *Service) Options(ctx context.Context, accountID string) (Options, error) {
	var o Options
	a, err := s.Store.EventAccount(ctx, accountID)
	if err != nil {
		return o, err
	}
	if a.Source == appevents.Email {
		if s.Mail == nil {
			return o, errNoMail
		}
		o.Folders, err = s.Mail.MailFolders(ctx, a.ID)
		return o, err
	}
	secret, err := s.secret(ctx, a.ID)
	if err != nil {
		return o, err
	}
	switch a.Source {
	case appevents.GitHub:
		o.Me = a.Name
		o.Repos, err = s.Client.GitHubRepos(ctx, secret)
	case appevents.Linear:
		var info appevents.LinearInfo
		info, err = s.Client.LinearInfo(ctx, secret)
		o.Me, o.Teams, o.States = info.User, info.Teams, info.States
	}
	return o, err
}

// AccountName names an account for people ("" when it is gone).
func (s *Service) AccountName(ctx context.Context, id string) string {
	a, err := s.Store.EventAccount(ctx, id)
	if err != nil {
		return ""
	}
	return a.Name
}

// secret returns the password or token of an account; "" for none.
func (s *Service) secret(ctx context.Context, accountID string) (string, error) {
	if accountID == "" {
		return "", nil
	}
	a, err := s.Store.EventAccount(ctx, accountID)
	if err != nil {
		return "", fmt.Errorf("the account was removed from Acorn: %w", appevents.ErrSignIn)
	}
	v, err := s.Store.EventAccountSecret(ctx, a)
	if err != nil {
		return "", fmt.Errorf("the stored key of %s cannot be read: %w", a.Name, appevents.ErrSignIn)
	}
	return v, nil
}

// Disconnect forgets an account.
func (s *Service) Disconnect(ctx context.Context, id string) error {
	a, err := s.Store.EventAccount(ctx, id)
	if err != nil {
		return err
	}
	if a.Source == appevents.Email && s.Mail != nil {
		return s.Mail.DeleteMail(ctx, id)
	}
	return s.Store.DeleteEventAccount(ctx, id)
}
