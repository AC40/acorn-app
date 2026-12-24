package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/gateway"
	"acorn/internal/notify"
	"acorn/internal/routines"
	"acorn/internal/store"
	"acorn/internal/threads"
)

// signInWait is how long a bot waits for the user to sign in again before
// it goes on without the connection. The card stays: when the user signs
// in later, the work starts again by itself.
var signInWait = 5 * time.Minute

// signIns shows the cards that ask the user to sign in to a connection
// again, and starts the work again after a late sign-in.
type signIns struct {
	st     *store.Store
	writer *threads.Writer
	notify *notify.Service
	rout   *routines.Service
	eng    *engine.Engine

	mu      sync.Mutex
	loaded  bool
	open    map[string]map[string]bool // connection id → items of open cards
	waiting map[string][]chan bool     // item id → tool calls that wait
}

func (s *signIns) load(ctx context.Context) {
	if s.loaded {
		return
	}
	s.loaded = true
	s.open, s.waiting = map[string]map[string]bool{}, map[string][]chan bool{}
	items, err := s.st.ItemsWithStatus(ctx, domain.KindSignIn, domain.ItemQueued)
	if err != nil {
		return
	}
	for _, it := range items {
		s.addOpen(signInData(it).ConnectionID, it.ID)
	}
}

func (s *signIns) addOpen(connID, itemID string) {
	if s.open[connID] == nil {
		s.open[connID] = map[string]bool{}
	}
	s.open[connID][itemID] = true
}

func signInData(it domain.Item) domain.SignInData {
	var d domain.SignInData
	_ = json.Unmarshal(it.Data, &d)
	return d
}

// ask shows the card and waits for the sign-in. It returns false with a
// text for the bot when the user did not sign in now.
func (s *signIns) ask(ctx context.Context, in gateway.SignInRequest) (bool, string) {
	key := engine.CallerKey(ctx, in.BotID, in.GroupID, in.TaskID)
	turnID := in.TurnID
	if turnID == "" && !in.NoWait {
		turnID = s.eng.CurrentTurn(key)
	}
	bot, err := s.st.Bot(ctx, in.BotID)
	if err != nil {
		return false, ""
	}
	threadID := bot.ThreadID
	var turn domain.Turn
	if turnID != "" {
		if turn, err = s.st.Turn(ctx, turnID); err == nil {
			threadID = turn.ThreadID
		}
	}
	d := domain.SignInData{ConnectionID: in.ConnectionID, ConnectionName: in.ConnectionName, State: domain.SignInWaiting}
	if turn.Trigger == "routine" || turn.Trigger == domain.KindTaskResults {
		d.RoutineID, d.RoutineName = s.routineOf(ctx, turn)
	}
	ch, item, fresh, err := s.show(ctx, bot, threadID, turnID, d, in.NoWait)
	if err != nil {
		return false, ""
	}
	if ch == nil && !in.NoWait {
		return false, "The user does not want to sign in to " + in.ConnectionName + " now. Go on without it."
	}
	if fresh && (in.NoWait || d.RoutineID != "" || in.TaskID != "") && s.notify != nil {
		body := "A watch cannot check it until you sign in again."
		if in.TaskID != "" {
			body = "A background task goes on after you sign in."
		} else if d.RoutineName != "" {
			body = d.RoutineName + " goes on after you sign in."
		}
		_, _ = s.notify.Notify(ctx, bot.ID, "Sign in to "+in.ConnectionName+" again", body, &item)
	}
	if in.NoWait {
		return false, "The sign-in to " + in.ConnectionName + " has expired. Sign in again in Settings › Connections."
	}
	limit := time.NewTimer(signInWait)
	defer limit.Stop()
	alive := time.NewTicker(2 * time.Second)
	defer alive.Stop()
	for {
		select {
		case ok := <-ch:
			if !ok {
				return false, "The user does not want to sign in to " + in.ConnectionName + " now. Go on without it."
			}
			return true, ""
		case <-limit.C:
			if s.pause(ctx, item, ch) {
				return true, "" // signed in at the last moment
			}
			return false, "The sign-in to " + in.ConnectionName + " has expired. The user has a card to sign in again and has not done it yet. " +
				"Finish what you can without " + in.ConnectionName + " and say in one sentence what waits for the sign-in. When they sign in, you are started again."
		case <-alive.C:
			if turnID != "" && s.eng.CurrentTurn(key) != turnID {
				s.leave(item, ch)
				return false, "The turn was stopped."
			}
		case <-ctx.Done():
			s.leave(item, ch)
			return false, "The turn was stopped."
		}
	}
}

func (s *signIns) routineOf(ctx context.Context, turn domain.Turn) (id, name string) {
	it, err := s.st.Item(ctx, turn.InputItemID)
	if err != nil {
		return "", ""
	}
	if it.Kind == domain.KindTaskResults {
		var d domain.TaskResultsData
		if _ = json.Unmarshal(it.Data, &d); d.Routine == nil {
			return "", ""
		}
		return d.Routine.ID, d.Routine.Name
	}
	var d domain.RoutineRunData
	_ = json.Unmarshal(it.Data, &d)
	return d.RoutineID, d.RoutineName
}

// show finds the open card of the connection in the thread or makes one.
// ch is nil when the user said "Not now" in this turn.
func (s *signIns) show(ctx context.Context, bot domain.Bot, threadID, turnID string, d domain.SignInData, noWait bool) (ch chan bool, itemID string, fresh bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load(ctx)
	cards, err := s.st.ItemsByKind(ctx, threadID, []string{domain.KindSignIn}, 0, 20)
	if err != nil {
		return nil, "", false, err
	}
	for i := len(cards) - 1; i >= 0 && itemID == ""; i-- {
		old := signInData(cards[i])
		switch {
		case old.ConnectionID != d.ConnectionID:
		case old.State == domain.SignInDismissed && turnID != "" && domain.Deref(cards[i].TurnID) == turnID:
			return nil, cards[i].ID, false, nil
		case old.State == domain.SignInWaiting && (old.RoutineID == d.RoutineID || noWait):
			itemID = cards[i].ID
			if old.Paused && !noWait {
				old.Paused = false
				cards[i].Data = domain.MustJSON(old)
				_ = s.writer.Update(ctx, &cards[i])
			}
		}
	}
	if itemID == "" {
		it := domain.Item{ThreadID: threadID, TurnID: domain.StrPtr(turnID), Kind: domain.KindSignIn, Author: threads.BotAuthor(bot),
			Status: domain.ItemQueued, Text: domain.Ptr("Sign in to " + d.ConnectionName + " again. The last sign-in has expired."),
			Data: domain.MustJSON(d)}
		if err := s.writer.Create(ctx, &it); err != nil {
			return nil, "", false, err
		}
		itemID, fresh = it.ID, true
		s.addOpen(d.ConnectionID, itemID)
	}
	if noWait {
		return nil, itemID, fresh, nil
	}
	ch = make(chan bool, 1)
	s.waiting[itemID] = append(s.waiting[itemID], ch)
	return ch, itemID, fresh, nil
}

func (s *signIns) dropLocked(itemID string, ch chan bool) {
	list := s.waiting[itemID][:0]
	for _, c := range s.waiting[itemID] {
		if c != ch {
			list = append(list, c)
		}
	}
	if s.waiting[itemID] = list; len(list) == 0 {
		delete(s.waiting, itemID)
	}
}

func (s *signIns) leave(itemID string, ch chan bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropLocked(itemID, ch)
}

// pause marks the card as "the bot no longer waits". It returns true when
// the sign-in came just now.
func (s *signIns) pause(ctx context.Context, itemID string, ch chan bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case ok := <-ch:
		return ok
	default:
	}
	s.dropLocked(itemID, ch)
	if it, err := s.st.Item(ctx, itemID); err == nil {
		d := signInData(it)
		d.Paused = true
		it.Data = domain.MustJSON(d)
		_ = s.writer.Update(ctx, &it)
	}
	return false
}

// signedIn closes the open cards of a connection that works again: calls
// that wait go on, and work that had stopped waiting starts again.
func (s *signIns) signedIn(connID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	type job struct {
		bot, thread string
		d           domain.SignInData
	}
	var jobs []job
	s.mu.Lock()
	s.load(ctx)
	ids := s.open[connID]
	delete(s.open, connID)
	for id := range ids {
		it, err := s.st.Item(ctx, id)
		if err != nil {
			continue
		}
		d := signInData(it)
		if d.State != domain.SignInWaiting {
			continue
		}
		waits := s.waiting[id]
		delete(s.waiting, id)
		d.State = domain.SignInDone
		if len(waits) == 0 && d.Paused {
			d.Resumed = true
			jobs = append(jobs, job{domain.Deref(it.Author.ID), it.ThreadID, d})
		}
		it.Status, it.Data = domain.ItemDone, domain.MustJSON(d)
		_ = s.writer.Update(ctx, &it)
		for _, ch := range waits {
			ch <- true
		}
	}
	s.mu.Unlock()
	started := map[string]bool{}
	for _, j := range jobs {
		key := j.bot + "/" + j.d.RoutineID + "/" + j.thread
		if started[key] {
			continue
		}
		started[key] = true
		if j.d.RoutineID != "" {
			_, _ = s.rout.RunNow(ctx, j.d.RoutineID)
			continue
		}
		text := fmt.Sprintf("The user signed in to %s again. Go on now with what you could not do because of it.", j.d.ConnectionName)
		if t, err := s.st.TaskByThread(ctx, j.thread); err == nil {
			_, _ = s.eng.MessageTask(ctx, t.OwnerID, t.ID, engine.MessageInput{Text: text})
			continue
		}
		if bot, err := s.st.Bot(ctx, j.bot); err == nil && bot.ThreadID == j.thread {
			_ = s.eng.SendSystem(ctx, j.bot, text)
		}
	}
}

// dismiss answers "Not now".
func (s *signIns) dismiss(ctx context.Context, itemID string) (domain.Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load(ctx)
	it, err := s.st.Item(ctx, itemID)
	if err != nil || it.Kind != domain.KindSignIn {
		return it, store.ErrNotFound
	}
	d := signInData(it)
	if d.State != domain.SignInWaiting {
		return it, nil
	}
	d.State = domain.SignInDismissed
	it.Status, it.Data = domain.ItemDone, domain.MustJSON(d)
	if err := s.writer.Update(ctx, &it); err != nil {
		return it, err
	}
	delete(s.open[d.ConnectionID], itemID)
	for _, ch := range s.waiting[itemID] {
		ch <- false
	}
	delete(s.waiting, itemID)
	return it, nil
}

// DismissSignIn implements the API's "Not now" on a sign-in card.
func (c *connectionService) DismissSignIn(ctx context.Context, itemID string) (domain.Item, error) {
	return c.signIns.dismiss(ctx, itemID)
}

func toolListKey(connID string) string { return "conn_tools:" + connID }

func (c *connectionService) saveTools(connID string, list []byte) {
	ctx := context.Background()
	if old, err := c.st.Setting(ctx, toolListKey(connID)); err == nil && old == string(list) {
		return
	}
	_ = c.st.SetSetting(ctx, toolListKey(connID), string(list))
}

func (c *connectionService) loadTools(ctx context.Context, connID string) []byte {
	v, _ := c.st.Setting(ctx, toolListKey(connID))
	return []byte(v)
}
