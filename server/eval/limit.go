package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"acorn/internal/usage"
)

// reading is how much of the Claude subscription is used, in percent.
type reading struct {
	At            time.Time
	Text          string
	Session, Week float64
}

// limitGuard keeps the runs of one command out of the limit of the
// subscription, and out of paid extra usage.
type limitGuard struct {
	maxWeek float64
	blind   bool
	read    func() (reading, error)

	mu     sync.Mutex
	unread bool // with -blind: asking again only makes the wait longer
}

// limitFlags adds the two flags of the guard to a command.
func limitFlags(fs *flag.FlagSet, maxWeek float64) *limitGuard {
	g := &limitGuard{read: subscription}
	fs.Float64Var(&g.maxWeek, "max-week", maxWeek, "stop when this much of the weekly limit of the subscription is used, in percent")
	fs.BoolVar(&g.blind, "blind", false, "go on when the limit cannot be read")
	return g
}

// Check is an error when a run must not go on. A limit that cannot be read
// counts as used up, unless the user said -blind.
func (g *limitGuard) Check() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.unread {
		return nil
	}
	l, err := g.read()
	switch {
	case err != nil && g.blind:
		g.unread = true
		return nil
	case err != nil:
		return fmt.Errorf("the limit of the subscription cannot be read (%w); -blind goes on without it", err)
	case l.Session >= 90 || l.Week >= g.maxWeek:
		return fmt.Errorf("the subscription is used up too far (%s)", l.Text)
	}
	return nil
}

// Print shows how much is used.
func (g *limitGuard) Print(when string) {
	l, err := g.read()
	if err != nil {
		l.Text = "not known: " + err.Error()
	}
	fmt.Printf("subscription %s: %s\n", when, l.Text)
}

// subscription reads how much of the Claude subscription is used. It only
// reads: it renews and changes nothing.
//
// Claude answers this question only now and then. A reading of the last ten
// minutes counts; when there is no answer, one of the last half hour does.
func subscription() (reading, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return reading{}, err
	}
	file := filepath.Join(home, ".cache", "acorn-eval", "limit.json")
	var last reading
	if raw, err := os.ReadFile(file); err == nil {
		_ = json.Unmarshal(raw, &last)
	}
	if time.Since(last.At) < 10*time.Minute {
		return last, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	l, err := (&usage.ClaudeReader{Home: home}).Read(ctx)
	if err != nil {
		if time.Since(last.At) < 30*time.Minute {
			return last, nil
		}
		return reading{}, err
	}
	now, weekly := reading{At: time.Now()}, false
	var parts []string
	for _, w := range l.Windows {
		parts = append(parts, fmt.Sprintf("%s %.1f%%", w.Label, w.UsedPercent))
		switch w.ID {
		case "five_hour":
			now.Session = w.UsedPercent
		case "seven_day":
			now.Week, weekly = w.UsedPercent, true
		}
	}
	if !weekly {
		return reading{}, errors.New("the answer has no weekly limit")
	}
	now.Text = strings.Join(parts, ", ")
	if raw, err := json.Marshal(now); err == nil {
		_ = os.WriteFile(file, raw, 0o600) // only a cache
	}
	return now, nil
}
