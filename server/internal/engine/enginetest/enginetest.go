// Package enginetest has the parts of an engine that a test does not care
// about.
package enginetest

import (
	"context"
	"net/http"

	"acorn/internal/domain"
)

// OpenSites lets every bot open every website.
type OpenSites struct{}

func (OpenSites) Check(context.Context, string, string) error     { return nil }
func (OpenSites) Client(_ string, base *http.Client) *http.Client { return base }
func (OpenSites) Note(domain.Bot) string                          { return "" }
func (OpenSites) Allow(context.Context, string, string) error     { return nil }

// NoLimits is the purse of a user who set no spending limit.
type NoLimits struct{}

func (NoLimits) MaySpend(context.Context, string, float64) error { return nil }
func (NoLimits) UsesFallback(context.Context, string) bool       { return false }
func (NoLimits) Counted(domain.Brain) bool                       { return false }

// NoNote has nothing to say about the programs of a bot.
func NoNote(context.Context, string) string { return "" }
