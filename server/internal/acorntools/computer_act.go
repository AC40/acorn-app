package acorntools

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/computer"
	"acorn/internal/domain"
	"acorn/internal/tools"
)

const (
	settleStep  = 200 * time.Millisecond
	settleShort = 1500 * time.Millisecond
	settleLong  = 3 * time.Second
	settleOpen  = 8 * time.Second
	stepsHelp   = `Steps look like this: [{"do":"press","element":"w0.3"},{"do":"press","name":"Save","role":"button"},{"do":"fill","element":"w0.4","text":"…"},{"do":"type","text":"…"},{"do":"key","keys":"cmd+s"},{"do":"open","target":"Notes"}]`
)

func (p *Provider) computerAct(ctx context.Context, call tools.Call) (tools.Result, error) {
	raw, reason := takeReason(call.Args)
	refuse := func(why string) (tools.Result, error) { return tools.Error("Nothing was done: " + why), nil }
	act, err := approvals.ParseComputerAct(raw)
	if err != nil {
		return refuse(err.Error() + ". " + stepsHelp)
	}
	c, err := p.computerOf(ctx, call, act.Device)
	if err != nil {
		return tools.Error(err.Error()), nil
	}
	act.Device = p.nameOf(ctx, c, act.Device)
	for i := range act.Steps {
		s := &act.Steps[i]
		if s.Control != "" {
			return refuse(fmt.Sprintf("step %d: control is not a field.", i+1))
		}
		if s.Element == "" {
			continue
		}
		if s.Control = c.control(act.App, s.Element); s.Control == "" {
			return refuse(fmt.Sprintf("step %d: Acorn does not know %s in %s. Look at the app first with computer_look, or give the text on the control as name.", i+1, s.Element, act.App))
		}
	}
	call.Args = domain.MustJSON(act)
	req := approvals.RequestFor(call, c.at.Turn)
	req.Reason, req.Preview, req.Class = reason, act.Preview(), act.Class()
	req.Title = upperFirst(approvals.Summary(req))
	d := p.Approvals.Check(ctx, req)
	if !d.Allowed {
		return tools.Error(d.Refused("nothing was done")), nil
	}
	turn := c.at.Turn
	if c, err = p.computerOf(ctx, call, c.dev.ID); err != nil {
		return tools.Error(err.Error()), nil
	}
	c.at.Turn = turn
	var texts []*string
	for i := range act.Steps {
		if act.Steps[i].Text != nil {
			full := *act.Steps[i].Text
			act.Steps[i].Text = &full
			texts = append(texts, &full)
		}
	}
	if err := c.fillSecrets(ctx, texts...); err != nil {
		return refuse(err.Error())
	}
	ctx, done := p.untilTurnEnds(ctx, c)
	defer done()
	run := stepRun{onComputer: c, act: act}
	if act.App != "" {
		run.req, run.sight = req, p.Approvals.SightAfter(ctx, req, act, d)
	}
	return run.all(ctx), nil
}

func (p *Provider) untilTurnEnds(ctx context.Context, c onComputer) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	if c.at.Turn != "" {
		over := p.Engine.TurnOver(c.at.Session, c.at.Turn)
		go func() {
			select {
			case <-over:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	return ctx, cancel
}

type stepRun struct {
	onComputer
	act   approvals.ComputerAct
	req   approvals.Request
	sight approvals.Sight
	blind bool
	last  *outline
}

func (r *stepRun) sees() bool { return r.sight != approvals.SeesNothing }

func (r *stepRun) stopSeeing() { r.sight, r.last = approvals.SeesNothing, nil }

func (r *stepRun) view(ctx context.Context, window *int, nodes int) (outline, error) {
	o, err := r.read(ctx, r.act.App, window, nodes)
	if err == nil && r.sight == approvals.SeesNamedApp && !o.isApp(r.act.App) {
		r.stopSeeing()
	}
	return o, err
}

func (r *stepRun) start(ctx context.Context) error {
	if err := r.stillAllowed(ctx); err != nil {
		return err
	}
	if !r.sees() || r.act.Steps[0].Do == "open" {
		return nil
	}
	o, err := r.view(ctx, r.act.Window, usualNodes)
	if err == nil {
		if r.sees() {
			r.last = &o
		}
		return nil
	}
	if !hasNoOutline(err) {
		return err
	}
	r.blind = true
	return nil
}

var noOutline = regexp.MustCompile(`^.+ gives no access to its windows \(Accessibility error -?[0-9]+\)\.`)

func hasNoOutline(err error) bool { return noOutline.MatchString(err.Error()) }

func (r *stepRun) all(ctx context.Context) tools.Result {
	n := len(r.act.Steps)
	done, why := 0, r.start(ctx)
	for ; why == nil && done < n; done++ {
		if why = r.step(ctx, done); why != nil {
			break
		}
		if why = r.settle(ctx, done); why != nil {
			done++
			break
		}
	}
	var m mixed
	if why != nil {
		m = r.reason(why)
	}
	switch {
	case why == nil && n == 1:
		m.own = "Done: " + r.stepID(0) + "."
	case why == nil:
		m.own = fmt.Sprintf("Done: all %d steps.", n)
	case done == n:
		m.own = fmt.Sprintf("All %d step(s) ran, but then: %s", n, m.own)
	default:
		m.own = fmt.Sprintf("Stopped at step %d of %d (%s): %s\n", done+1, n, r.stepID(done), m.own)
		if done == 0 {
			m.own += "No step ran."
		} else {
			m.own += fmt.Sprintf("Steps 1 to %d ran. Step %d and later did not.", done, done+1)
		}
		if errors.Is(why, computer.ErrTimeout) {
			m.own += fmt.Sprintf(" Step %d may have run all the same: look before you do it again.", done+1)
		}
	}
	failed := why != nil && done < n
	marks := why != nil
	if ctx.Err() == nil {
		r.checkSight(ctx)
		if r.sees() && !r.blind && r.last == nil {
			if o, err := r.view(ctx, r.act.Window, usualNodes); err == nil && r.sees() {
				r.last = &o
			}
		}
	}
	switch {
	case ctx.Err() != nil:
	case r.act.App == "":
		m.own += "\nLook at the screen or at the app to see the result."
	case !r.sees():
		m.own += "\nThe window was not read again: computer_look has to ask for that."
	case r.blind:
		m.own += "\nThis app gives no outline. Look at a picture of it to see the result."
	case r.last != nil:
		m, marks = m.and(r.news(r.act.App, r.act.Window, *r.last)), true
	}
	out := tools.Text(m.own)
	if marks {
		out = r.answer(context.WithoutCancel(ctx), m, "A window")
	}
	out.IsError = failed
	return out
}

func (r *stepRun) stepID(i int) string {
	return strings.TrimSpace(r.act.Steps[i].Do + " " + r.act.Steps[i].Element)
}

func (r *stepRun) step(ctx context.Context, i int) error {
	if err := r.stillAllowed(ctx); err != nil {
		return err
	}
	s := r.act.Steps[i]
	if s.Element != "" {
		if err := r.isStill(ctx, s); err != nil {
			return err
		}
	}
	action, args := r.act.OldCall(i)
	_, err := r.do(ctx, action, args, 0)
	r.last = nil
	if s.Do == "open" {
		return err
	}
	if err != nil && r.sight == approvals.SeesNamedApp {
		if o, noTree := r.view(ctx, r.act.Window, usualNodes); noTree == nil && r.sees() {
			r.last = &o
		}
	}
	return r.withoutContent(err)
}

func (r *stepRun) stillAllowed(ctx context.Context) error {
	if ctx.Err() != nil || r.at.Turn != "" && !r.p.Engine.TurnAlive(r.at.Turn) {
		return errStopped
	}
	bot, err := r.p.Store.Bot(ctx, r.bot.ID)
	if err != nil {
		return inOwnWords(err)
	}
	if !bot.Permissions.UseComputer {
		return inOwnWords(errors.New("this bot may no longer use the computer"))
	}
	r.checkSight(ctx)
	_, err = r.p.Computer.Pick(ctx, r.dev.ID)
	return inOwnWords(err)
}

func (r *stepRun) checkSight(ctx context.Context) {
	if r.sees() && r.p.Approvals.ReadingHeld(ctx, r.req, r.act) {
		r.stopSeeing()
	}
}

var plainErrors = []string{"The user stopped computer use on this Mac.", "Computer use is turned off on this Mac.", "This device does not allow bots to use it.",
	"Clicking, typing and key presses need the Accessibility permission", "macOS is not giving access to ", "The user does not allow ", "Bots can't use Acorn's own windows.", "Canceled."}

func (r *stepRun) withoutContent(err error) error {
	if err == nil || r.sees() || r.act.App == "" || errors.Is(err, computer.ErrTimeout) || errors.Is(err, computer.ErrNoDevice) || errors.Is(err, context.Canceled) ||
		slices.ContainsFunc(plainErrors, func(p string) bool { return strings.HasPrefix(err.Error(), p) }) {
		return err
	}
	return inOwnWords(errors.New("the Mac could not do it. The reason can show what is in the window, so computer_look has to ask first"))
}

func (r *stepRun) isStill(ctx context.Context, s approvals.ComputerStep) error {
	if r.last == nil || r.last.controls[s.Element] == "" {
		o, err := r.view(ctx, nil, mostNodes)
		if err != nil {
			return r.withoutContent(err)
		}
		if now := o.controls[s.Element]; now != s.Control {
			return r.movedError(s, now)
		}
		return nil
	}
	if now := r.last.controls[s.Element]; now != s.Control {
		return r.movedError(s, now)
	}
	return nil
}

func (r *stepRun) movedError(s approvals.ComputerStep, now string) error {
	if !r.sees() {
		return inOwnWords(fmt.Errorf("the window changed, and %s is not the same any more", s.Element))
	}
	if now == "" {
		return inOwnWords(fmt.Errorf("the window changed, and %s is not there any more", s.Element))
	}
	return mixedError{mixed{fmt.Sprintf("the window changed, and %s is another control now", s.Element), fmt.Sprintf("%s is now %s, not %s", s.Element, now, s.Control)}, nil}
}

func (r *stepRun) settle(ctx context.Context, i int) error {
	last := i == len(r.act.Steps)-1
	if r.act.App == "" || !r.sees() || r.blind {
		return pause(ctx, 2*settleStep)
	}
	if !last && r.act.Steps[i].Do == "fill" && r.act.Steps[i+1].Do == "fill" {
		return nil
	}
	limit := settleShort
	if last {
		limit = settleLong
	}
	opens := r.act.Steps[i].Do == "open"
	if opens {
		limit = settleOpen
	}
	end := time.Now().Add(limit)
	var before *outline
	for {
		if err := pause(ctx, settleStep); err != nil {
			return err
		}
		o, err := r.view(ctx, r.act.Window, usualNodes)
		switch {
		case !r.sees():
			return nil
		case err != nil && opens && time.Now().Before(end) && ctx.Err() == nil:
			continue
		case err != nil && opens && hasNoOutline(err):
			r.blind = true
			return nil
		case err != nil:
			m := r.reason(err)
			m.own = "the app cannot be read any more: " + m.own
			return mixedError{m, err}
		case before != nil && before.sameAs(o) && (!opens || o.windows > 0) || !time.Now().Before(end):
			r.last = &o
			return nil
		}
		before = &o
	}
}

func pause(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return errStopped
	}
}

var errStopped = inOwnWords(errors.New("the work was stopped"))
