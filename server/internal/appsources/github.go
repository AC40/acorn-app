package appsources

import (
	"context"
	"slices"
	"strings"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/domain"
)

type github struct{ *Service }

func (g github) check(c domain.EventConfig, keep *domain.EventConfig) error {
	for _, r := range c.Repos {
		if strings.TrimSpace(r) == "" {
			continue
		}
		r, err := appevents.ParseRepo(r)
		if err != nil {
			return InvalidError{err.Error()}
		}
		if !slices.ContainsFunc(keep.Repos, func(x string) bool { return strings.EqualFold(x, r) }) {
			keep.Repos = append(keep.Repos, r)
		}
	}
	if len(keep.Repos) == 0 {
		return invalid("pick a repository, written as owner/name")
	}
	if len(keep.Repos) > MaxRepos {
		return invalid("a trigger can look at %d repositories at most", MaxRepos)
	}
	return nil
}

// fetch returns the latest events of each repository.
func (g github) fetch(ctx context.Context, c domain.EventConfig) ([][]appevents.Event, error) {
	token, err := g.secret(ctx, c.AccountID)
	if err != nil {
		return nil, err
	}
	lists := make([][]appevents.Event, len(c.Repos))
	for i, repo := range c.Repos {
		if lists[i], err = g.Client.GitHub(ctx, token, repo, c.Events); err != nil {
			return nil, err
		}
	}
	return lists, nil
}

func (g github) read(ctx context.Context, _ string, c domain.EventConfig, _ *memory, _ time.Time) (takeFunc, time.Duration, error) {
	lists, err := g.fetch(ctx, c)
	return func(m *memory, now time.Time) (out []appevents.Event) {
		for i, repo := range c.Repos {
			out = append(out, m.list(repo).Take(lists[i], now)...)
		}
		return out
	}, 0, err
}

func (g github) sample(ctx context.Context, _ string, c domain.EventConfig, _ time.Time) ([]appevents.Event, string, error) {
	lists, err := g.fetch(ctx, c)
	return newestFirst(slices.Concat(lists...)), "the latest activity", err
}
