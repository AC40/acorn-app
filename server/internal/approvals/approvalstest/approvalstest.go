// Package approvalstest puts another engine behind the approvals of a test.
package approvalstest

import (
	"context"
	"errors"

	"acorn/internal/approvals"
	"acorn/internal/domain"
)

// None is an engine in which no turn runs and no check answers.
type None struct{}

func (None) TurnInfo(_ context.Context, botID, _, _ string) approvals.TurnInfo {
	return approvals.TurnInfo{Session: domain.ChatSession(botID)}
}
func (None) TurnAlive(string) bool { return false }
func (None) AskReviewer(context.Context, string, string) (string, string, error) {
	return "", "", errors.New("the test has no reviewer")
}
func (None) WarmReviewer(string)                                     {}
func (None) ReviewAllowed(approvals.Request, domain.ApprovalReview)  {}
func (None) ReviewBlocked(domain.ApprovalRequest)                    {}
func (None) ApprovalChanged(domain.ApprovalRequest)                  {}
func (None) LateDecision(domain.ApprovalRequest, approvals.Decision) {}

type changed struct {
	approvals.Engine
	turn func(ctx context.Context, botID, turnID, threadID string) approvals.TurnInfo
	ask  func(ctx context.Context, botID, prompt string) (answer, model string, err error)
}

func (c *changed) TurnInfo(ctx context.Context, botID, turnID, threadID string) approvals.TurnInfo {
	return c.turn(ctx, botID, turnID, threadID)
}

func (c *changed) AskReviewer(ctx context.Context, botID, prompt string) (string, string, error) {
	return c.ask(ctx, botID, prompt)
}

func change(s *approvals.Service) *changed {
	c, ok := s.Engine.(*changed)
	if !ok {
		c = &changed{Engine: s.Engine, turn: s.Engine.TurnInfo, ask: s.Engine.AskReviewer}
		s.Engine = c
	}
	return c
}

// Turn lets f describe the turns.
func Turn(s *approvals.Service, f func(ctx context.Context, botID, turnID, threadID string) approvals.TurnInfo) {
	change(s).turn = f
}

// Ask lets f answer for the reviewer.
func Ask(s *approvals.Service, f func(ctx context.Context, botID, prompt string) (answer, model string, err error)) {
	change(s).ask = f
}
