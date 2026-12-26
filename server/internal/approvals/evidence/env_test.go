package evidence

import (
	"testing"

	"acorn/internal/approvals/approvalstest"
	"acorn/internal/domain"
)

type env struct {
	*Finder
	*approvalstest.Env
}

func newEnv(t testing.TB) *env {
	t.Helper()
	e := approvalstest.NewEnv(t, approvalstest.None{})
	return &env{Finder: New(e.Store, e.Files, e.Approvals, domain.Now), Env: e}
}
