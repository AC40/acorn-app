package connections

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/gateway"
	"acorn/internal/store"
	"acorn/internal/threads"
)

// signInWait is how long a bot waits for the user to sign in again before
// it goes on without the connection. The card stays: when the user signs
// in later, the work starts again by itself.
const signInWait = 5 * time.Minute

// signIns shows the cards that ask the user to sign in to a connection
// again, and starts the work again after a late sign-in.
type signIns struct {
	Deps
	wait time.Duration

	mu      sync.Mutex
	open    map[string]map[string]bool // connection id → items of open cards
	waiting map[string][]chan bool     // item id → tool calls that wait
}

// newSignIns takes up the cards that were open when the server stopped.
func newSignIns(ctx context.Context, d Deps) (*signIns, error) {
	s := &signIns{Deps: d, wait: signInWait, open: map[string]map[string]bool{}, waiting: map[string][]chan bool{}}
	items, err := s.Store.ItemsWithStatus(ctx, domain.KindSignIn, domain.ItemQueued)
	if err != nil {
		return nil, fmt.Errorf("read the open sign-in cards: %w", err)
	}
	for _, it := range items {
		s.addOpen(signInData(it).ConnectionID, it.ID)
	}
	return s, nil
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
	turnID := in.TurnID
	if turnID == "" && !in.NoWait {
		turnID = s.Engine.CurrentTurn(in.Session)
	}
	bot, err := s.Store.Bot(ctx, in.BotID)
	if err != nil {
		return false, ""
	}
	threadID := bot.ThreadID
	var turn domain.Turn
	if turnID != "" {
		if turn, err = s.Store.Turn(ctx, turnID); err == nil {
			threadID = turn.ThreadID
		}
	}
	d := domain.SignInData{ConnectionID: in.ConnectionID, ConnectionName: in.ConnectionName, State: domain.SignInWaiting}
	if turn.Trigger == domain.TurnByRoutine || turn.Trigger == domain.TurnByTaskResults {
		d.RoutineID, d.RoutineName = s.routineOf(ctx, turn)
	}
	ch, item, fresh, err := s.show(ctx, bot, threadID, turnID, d, in.NoWait)
	if err != nil {
		return false, ""
	}
	if ch == nil && !in.NoWait {
		return false, "The user does not want to sign in to " + in.ConnectionName + " now. Go on without it."
	}
	if fresh && (in.NoWait || d.RoutineID != "" || in.TaskID() != "") {
		body := "A watch cannot check it until you sign in again."
		if in.TaskID() != "" {
			body = "A background task goes on after you sign in."
		} else if d.RoutineName != "" {
			body = d.RoutineName + " goes on after you sign in."
		}
		_, _ = s.Notify.Notify(ctx, bot.ID, "Sign in to "+in.ConnectionName+" again", body, &item)
	}
	if in.NoWait {
		return false, "The sign-in to " + in.ConnectionName + " has expired. Sign in again in Settings › Connections."
	}
	limit := time.NewTimer(s.wait)
	defer limit.Stop()
	var over <-chan struct{} // never, when no turn asks
	if turnID != "" {
		over = s.Engine.TurnOver(in.Session, turnID)
	}
	select {
	case ok := <-ch:
		if !ok {
			return false, "The user does not want to sign in to " + in.ConnectionName + " now. Go on without it."
		}
		return true, ""
	case <-limit.C:
		signedIn, err := s.pause(ctx, item, ch)
		switch {
		case signedIn: // at the last moment
			return true, ""
		case err != nil:
			s.Log.Error("connections: a sign-in card does not remember that the bot goes on without it", "item", item, "err", err)
			return false, "The sign-in to " + in.ConnectionName + " has expired. Go on without it, and say in one sentence what the user has to ask for again after the sign-in."
		}
		return false, "The sign-in to " + in.ConnectionName + " has expired. The user has a card to sign in again and has not done it yet. " +
			"Finish what you can without " + in.ConnectionName + " and say in one sentence what waits for the sign-in. When they sign in, you are started again."
	case <-over:
	case <-ctx.Done():
	}
	s.leave(item, ch)
	return false, "The turn was stopped."
}

func (s *signIns) routineOf(ctx context.Context, turn domain.Turn) (id, name string) {
	it, err := s.Store.Item(ctx, turn.InputItemID)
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
	cards, err := s.Store.ItemsByKind(ctx, threadID, []domain.ItemKind{domain.KindSignIn}, 0, 20)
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
				_ = s.Writer.Update(ctx, &cards[i])
			}
		}
	}
	if itemID == "" {
		it := domain.Item{ThreadID: threadID, TurnID: domain.StrPtr(turnID), Kind: domain.KindSignIn, Author: threads.BotAuthor(bot),
			Status: domain.ItemQueued, Text: domain.Ptr("Sign in to " + d.ConnectionName + " again. The last sign-in has expired."),
			Data: domain.MustJSON(d)}
		if err := s.Writer.Create(ctx, &it); err != nil {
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

// pause marks the card as "the bot no longer waits": only with that mark does
// a later sign-in start the work again. It returns true when the sign-in came
// just now.
func (s *signIns) pause(ctx context.Context, itemID string, ch chan bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case ok := <-ch:
		return ok, nil
	default:
	}
	s.dropLocked(itemID, ch)
	_, err := s.edit(ctx, itemID, func(it *domain.Item, d *domain.SignInData) { d.Paused = true })
	return false, err
}

// edit changes a card. Callers hold mu.
func (s *signIns) edit(ctx context.Context, itemID string, change func(it *domain.Item, d *domain.SignInData)) (domain.Item, error) {
	it, err := s.Store.Item(ctx, itemID)
	if err != nil {
		return it, err
	}
	d := signInData(it)
	change(&it, &d)
	it.Data = domain.MustJSON(d)
	return it, s.Writer.Update(ctx, &it)
}

// signedIn closes the open cards of a connection that works again: calls
// that wait go on, and work that had stopped waiting starts again.
func (s *signIns) signedIn(connID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	started := map[string]bool{}
	for _, it := range s.closeCards(ctx, connID) {
		d, bot := signInData(it), domain.Deref(it.Author.ID)
		key := bot + "/" + d.RoutineID + "/" + it.ThreadID
		ok, known := started[key]
		if !known {
			err := s.startAgain(ctx, it, d)
			if ok = err == nil; !ok {
				s.Log.Error("connections: work does not go on after a sign-in", "connection", connID, "thread", it.ThreadID, "err", err)
				if !errors.Is(err, store.ErrNotFound) { // else the user has deleted it since
					_, _ = s.Notify.Notify(ctx, bot, "Signed in to "+d.ConnectionName, cmp.Or(d.RoutineName, "The work that waited for it")+" could not start again by itself.", &it.ID)
				}
			}
			started[key] = ok
		}
		if !ok {
			continue
		}
		s.mu.Lock()
		_, err := s.edit(ctx, it.ID, func(_ *domain.Item, d *domain.SignInData) { d.Resumed = true })
		s.mu.Unlock()
		if err != nil {
			s.Log.Error("connections: a sign-in card does not show that the work goes on", "item", it.ID, "err", err)
		}
	}
}

// closeCards marks the open cards of a connection as done, lets the calls that
// wait go on, and returns the cards whose work had stopped waiting.
func (s *signIns) closeCards(ctx context.Context, connID string) (paused []domain.Item) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.open[connID] {
		resume := false
		it, err := s.edit(ctx, id, func(it *domain.Item, d *domain.SignInData) {
			resume = d.Paused && len(s.waiting[id]) == 0
			it.Status, d.State = domain.ItemDone, domain.SignInDone
		})
		for _, ch := range s.waiting[id] {
			ch <- true
		}
		delete(s.waiting, id)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			// The card stays open here, so that the next sign-in finds it.
			s.Log.Error("connections: a sign-in card stays open", "item", id, "err", err)
			continue
		}
		delete(s.open[connID], id)
		if err == nil && resume {
			paused = append(paused, it)
		}
	}
	return paused
}

// startAgain takes up the work of a card: a routine gets a new run, a task and
// a chat hear that they can go on.
func (s *signIns) startAgain(ctx context.Context, it domain.Item, d domain.SignInData) error {
	if d.RoutineID != "" {
		_, err := s.Routines.RunNow(ctx, d.RoutineID)
		return err
	}
	text := fmt.Sprintf("The user signed in to %s again. Go on now with what you could not do because of it.", d.ConnectionName)
	t, err := s.Store.TaskByThread(ctx, it.ThreadID)
	if err == nil {
		_, err = s.Engine.MessageTask(ctx, t.OwnerID, t.ID, engine.MessageInput{Text: text})
		return err
	}
	bot, err := s.Store.Bot(ctx, domain.Deref(it.Author.ID))
	if err != nil {
		return err
	}
	if bot.ThreadID != it.ThreadID {
		return errors.New("only the chat of a bot, its tasks and its routines go on by themselves")
	}
	return s.Engine.SendSystem(ctx, bot.ID, text)
}

// dismiss answers "Not now".
func (s *signIns) dismiss(ctx context.Context, itemID string) (domain.Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err := s.Store.Item(ctx, itemID)
	if err != nil || it.Kind != domain.KindSignIn {
		return it, store.ErrNotFound
	}
	d := signInData(it)
	if d.State != domain.SignInWaiting {
		return it, nil
	}
	d.State = domain.SignInDismissed
	it.Status, it.Data = domain.ItemDone, domain.MustJSON(d)
	if err := s.Writer.Update(ctx, &it); err != nil {
		return it, err
	}
	delete(s.open[d.ConnectionID], itemID)
	for _, ch := range s.waiting[itemID] {
		ch <- false
	}
	delete(s.waiting, itemID)
	return it, nil
}
