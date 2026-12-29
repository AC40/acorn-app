package evidence

import (
	"testing"

	"acorn/internal/approvals/approvalstest"
)

type env struct {
	*Finder
	*approvalstest.Env
}

func newEnv(t testing.TB) *env {
	t.Helper()
	e := approvalstest.NewEnv(t, approvalstest.None{})
	return &env{Finder: New(e.Store, e.Files, e.Approvals), Env: e}
}
