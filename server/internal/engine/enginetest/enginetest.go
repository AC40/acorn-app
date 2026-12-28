package enginetest

import (
	"context"
	"net/http"

	"acorn/internal/domain"
)

type OpenSites struct{}

func (OpenSites) Check(context.Context, string, string) error     { return nil }
func (OpenSites) Client(_ string, base *http.Client) *http.Client { return base }
func (OpenSites) Note(domain.Bot) string                          { return "" }
func (OpenSites) Allow(context.Context, string, string) error     { return nil }

type NoLimits struct{}

func (NoLimits) MaySpend(context.Context, string, float64) error { return nil }
func (NoLimits) UsesFallback(context.Context, string) bool       { return false }
func (NoLimits) Counted(domain.Brain) bool                       { return false }

func NoNote(context.Context, string) string { return "" }
