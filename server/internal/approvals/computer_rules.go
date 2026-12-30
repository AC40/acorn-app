package approvals

import (
	"cmp"
	"slices"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

type computerPart struct {
	Request
	words []string
}

type computerCall struct {
	parts   []computerPart
	lines   []string
	hidden  []hiddenCall
	script  *Request
	newName string
}

func computerCallOf(req Request) (computerCall, bool) {
	if req.Kind != KindComputer || !req.own() {
		return computerCall{}, false
	}
	switch req.Tool {
	case ToolComputerAct:
		c := computerCall{newName: req.Tool}
		if a, err := ParseComputerAct(req.Input); err == nil {
			c.parts, c.lines = a.parts(req), a.Lines()
		}
		return c, true
	case ToolComputerLook:
		c := computerCall{newName: req.Tool}
		if l, err := ParseComputerLook(req.Input); err == nil {
			c.lines = []string{l.Preview()}
			for _, p := range l.parts(req) {
				c.parts = append(c.parts, computerPart{Request: p})
			}
		}
		return c, true
	case ToolComputerShell:
		c := computerCall{parts: []computerPart{{Request: req}}}
		c.hidden = behindCommand(req)
		if script, ok := onlyScript(cmp.Or(req.Preview, req.Title)); ok {
			r := oldRequest(req, runsScript, map[string]any{"script": script})
			c.script = &r
		}
		return c, true
	}
	if name := tools.NewNameOf(req.Tool); name == ToolComputerAct || name == ToolComputerLook {
		return computerCall{parts: []computerPart{{Request: req}}, lines: []string{req.Preview, req.Title}, newName: name}, true
	}
	return computerCall{}, false
}

func ruleMatches(r domain.ApprovalRule, req Request) bool {
	if _, ok := computerCallOf(req); !ok {
		return plainMatches(r, req)
	}
	return bestRule([]domain.ApprovalRule{r}, req) != nil
}

func bestRule(rules []domain.ApprovalRule, req Request) *domain.ApprovalRule {
	plain := func(req Request) *domain.ApprovalRule {
		return bestOf(rules, func(r domain.ApprovalRule) bool { return plainMatches(r, req) })
	}
	c, ok := computerCallOf(req)
	if !ok {
		return plain(req)
	}
	var caught, allowed *domain.ApprovalRule
	catch := func(r *domain.ApprovalRule) bool {
		if r == nil || r.Action == domain.ActionAllow {
			return false
		}
		if caught == nil || strictness(r.Action) > strictness(caught.Action) {
			caught = r
		}
		return true
	}
	named := bestOf(rules, func(r domain.ApprovalRule) bool { return c.named(r, req) })
	catch(named)
	open := len(c.parts) == 0
	for _, p := range c.parts {
		if r := bestOf(rules, func(r domain.ApprovalRule) bool { return p.coveredBy(r) }); r == nil {
			open = true
		} else if !catch(r) && allowed == nil {
			allowed = r
		}
	}
	for _, h := range c.hidden {
		catch(bestOf(rules, h.heldBy))
	}
	switch {
	case caught != nil:
		return caught
	case !open:
		return allowed
	case named != nil:
		return named
	case c.script != nil:
		return bestOf(rules, func(r domain.ApprovalRule) bool { return onlyOldName(r) && plainMatches(r, *c.script) })
	}
	return nil
}

func (p computerPart) coveredBy(r domain.ApprovalRule) bool {
	return plainMatches(r, p.Request) || r.Action != domain.ActionAllow && slices.ContainsFunc(p.words, func(w string) bool {
		x := p.Request
		x.Preview = w
		return plainMatches(r, x)
	})
}

func (c computerCall) named(r domain.ApprovalRule, req Request) bool {
	tool := r.Match.Tool
	if c.newName == "" || tool == "" {
		return false
	}
	literal := strings.EqualFold(tool, c.newName)
	if !literal && (r.Action == domain.ActionAllow || r.Match.Exact || !Glob(tool, c.newName) || slices.ContainsFunc(c.parts, func(p computerPart) bool { return Glob(tool, p.Tool) })) {
		return false
	}
	alias := req.Tool != c.newName
	if alias && r.Action == domain.ActionAllow {
		return false
	}
	req.Tool = c.newName
	if r.Match.Exact || r.Match.Pattern == "" {
		return plainMatches(r, req)
	}
	matches := func(line string) bool {
		x := req
		x.Preview, x.Title = line, line
		return plainMatches(r, x)
	}
	if r.Action == domain.ActionAllow {
		return len(c.lines) > 0 && !slices.ContainsFunc(c.lines, func(l string) bool { return !matches(l) })
	}
	return plainMatches(r, req) || slices.ContainsFunc(c.lines, matches)
}

func onlyOldName(r domain.ApprovalRule) bool {
	return r.Match.Tool != "" && !Glob(r.Match.Tool, ToolComputerShell)
}
