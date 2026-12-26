package app

import (
	"context"
	"errors"

	"acorn/internal/domain"
	"acorn/internal/native"
	"acorn/internal/store"
)

// keyStore keeps provider records in the store; keys are sealed there.
type keyStore struct{ st *store.Store }

func (k keyStore) record(ctx context.Context, p domain.Provider) (native.ProviderRecord, error) {
	key, err := k.st.ProviderKey(ctx, p.ID)
	if err != nil {
		return native.ProviderRecord{}, err
	}
	return native.ProviderRecord{ID: p.ID, Name: p.Name, Kind: p.Kind, BaseURL: p.BaseURL, APIKey: key,
		Enabled: p.Enabled, UpdatedAt: p.UpdatedAt}, nil
}

func (k keyStore) ListProviders(ctx context.Context) ([]native.ProviderRecord, error) {
	ps, err := k.st.Providers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]native.ProviderRecord, 0, len(ps))
	for _, p := range ps {
		r, err := k.record(ctx, p)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (k keyStore) GetProvider(ctx context.Context, id string) (native.ProviderRecord, bool, error) {
	p, err := k.st.Provider(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return native.ProviderRecord{}, false, nil
	}
	if err != nil {
		return native.ProviderRecord{}, false, err
	}
	r, err := k.record(ctx, p)
	return r, err == nil, err
}

func (k keyStore) PutProvider(ctx context.Context, rec native.ProviderRecord) error {
	created := rec.UpdatedAt
	if old, err := k.st.Provider(ctx, rec.ID); err == nil {
		created = old.CreatedAt
	}
	if created.IsZero() {
		created = domain.Now()
	}
	key := rec.APIKey
	return k.st.PutProvider(ctx, domain.Provider{ID: rec.ID, Name: rec.Name, Kind: rec.Kind, BaseURL: rec.BaseURL,
		Enabled: rec.Enabled, CreatedAt: created, UpdatedAt: rec.UpdatedAt}, &key)
}

func (k keyStore) DeleteProvider(ctx context.Context, id string) error {
	err := k.st.DeleteProvider(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}
