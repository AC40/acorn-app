package mailaccounts

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

// modelError is text for the bot.
type modelError struct{ text string }

func (e modelError) Error() string { return e.text }

func errorf(format string, a ...any) error { return modelError{fmt.Sprintf(format, a...)} }

// closed is an account that the bot has, but that is not open in the present
// conversation, because a bot without it reads along.
type closed struct {
	account domain.MailAccount
	readers []string // names of the bots without access
}

func (c closed) String() string {
	return fmt.Sprintf("%s is not open in this conversation: %s would read along and has no access to it. The user can ask you in your own chat, or give %s access in Settings › Connections.",
		c.account.Address, joinAnd(c.readers), map[bool]string{true: "that bot", false: "those bots"}[len(c.readers) == 1])
}

func joinAnd(l []string) string {
	if len(l) < 2 {
		return strings.Join(l, "")
	}
	return strings.Join(l[:len(l)-1], ", ") + " and " + l[len(l)-1]
}

// circle lists the accounts that a call may use: those the user gave the bot
// and every other bot that reads along.
func (s *Service) circle(ctx context.Context, call tools.Call) (open []domain.MailAccount, shut []closed, err error) {
	mine, err := s.ForBot(ctx, call.BotID)
	if err != nil {
		return nil, nil, err
	}
	readers, err := s.Engine.Readers(ctx, call)
	if err != nil {
		return nil, nil, errorf("It could not be checked who reads along in this conversation, so your mail accounts stay closed here.")
	}
	for _, a := range mine {
		var without []string
		for _, id := range readers {
			if slices.Contains(a.BotIDs, id) {
				continue
			}
			name := "another bot"
			if b, err := s.Store.Bot(ctx, id); err == nil {
				name = b.Name
			}
			without = append(without, name)
		}
		if len(without) == 0 {
			open = append(open, a)
		} else {
			shut = append(shut, closed{a, without})
		}
	}
	return open, shut, nil
}

// stillOpen returns accounts as they are now. The answer of the user can take
// hours, and the user can have taken an account away in that time.
func (s *Service) stillOpen(ctx context.Context, call tools.Call, done string, accounts ...domain.MailAccount) ([]domain.MailAccount, error) {
	open, _, err := s.circle(ctx, call)
	if err != nil {
		return nil, err
	}
	out := make([]domain.MailAccount, len(accounts))
	for n, a := range accounts {
		i := slices.IndexFunc(open, func(x domain.MailAccount) bool { return x.ID == a.ID })
		if i < 0 {
			return nil, errorf("You may not use %s any more, so nothing was %s.", a.Address, done)
		}
		out[n] = open[i]
	}
	return out, nil
}

const noAccounts = "You have no mail account. The user can give you one in Settings › Connections."

// accounts is circle for a tool: it is an error when nothing is open.
func (s *Service) accounts(ctx context.Context, call tools.Call) ([]domain.MailAccount, []string, error) {
	open, shut, err := s.circle(ctx, call)
	if err != nil {
		return nil, nil, err
	}
	var notes []string
	for _, c := range shut {
		notes = append(notes, c.String())
	}
	if len(open) == 0 {
		if len(notes) > 0 {
			return nil, nil, modelError{strings.Join(notes, " ")}
		}
		return nil, nil, modelError{noAccounts}
	}
	return open, notes, nil
}

// account picks the account a tool names. Without a name there must be only
// one.
func (s *Service) account(ctx context.Context, call tools.Call, name string) (domain.MailAccount, error) {
	open, notes, err := s.accounts(ctx, call)
	if err != nil {
		return domain.MailAccount{}, err
	}
	name = strings.TrimSpace(name)
	var all []string
	for _, a := range open {
		if name != "" && (strings.EqualFold(a.Address, name) || a.ID == name || a.Name != "" && strings.EqualFold(a.Name, name)) {
			return a, nil
		}
		all = append(all, a.Address)
	}
	if name == "" {
		if len(open) == 1 {
			return open[0], nil
		}
		return domain.MailAccount{}, errorf("account is missing. Say which one: %s.", strings.Join(all, ", "))
	}
	return domain.MailAccount{}, errorf("You have no account %q here. You have: %s. %s", name, strings.Join(all, ", "), strings.Join(notes, " "))
}

func ids(l []domain.MailAccount) []string {
	out := make([]string, len(l))
	for i, a := range l {
		out[i] = a.ID
	}
	return out
}

// mail finds a mail by its id, only in accounts that are open.
func (s *Service) mail(ctx context.Context, call tools.Call, id string) (storedMail, domain.MailAccount, error) {
	open, notes, err := s.accounts(ctx, call)
	if err != nil {
		return storedMail{}, domain.MailAccount{}, err
	}
	m, ok, err := s.copy.mail(ctx, ids(open), id)
	if err != nil {
		return m, domain.MailAccount{}, err
	}
	if !ok {
		hint := ""
		if len(notes) > 0 {
			hint = " " + strings.Join(notes, " ")
		}
		return m, domain.MailAccount{}, errorf("There is no mail %q. It may have been moved or deleted; look for it with mailbox_search.%s", domain.Truncate(id, 40), hint)
	}
	return m, open[slices.IndexFunc(open, func(a domain.MailAccount) bool { return a.ID == m.Account })], nil
}

// SessionKey changes when the bot's accounts change, so that a new session
// sees the right tools.
func (s *Service) SessionKey(ctx context.Context, botID string) string {
	l, err := s.ForBot(ctx, botID)
	if err != nil || len(l) == 0 {
		return ""
	}
	parts := []string{"mail"}
	for _, a := range l {
		parts = append(parts, a.Address+"/"+a.Sending)
	}
	return strings.Join(parts, " ")
}

// Prompt tells a bot about its accounts.
func (s *Service) Prompt(ctx context.Context, botID string) string {
	l, err := s.ForBot(ctx, botID)
	if err != nil {
		return ""
	}
	if len(l) == 0 {
		return "- You have no mail account of the user (mailbox_* tools). When the user wants you to read or write their mail, tell them to add the address in Settings › Connections and to choose you there. Never ask for a mail password.\n"
	}
	var names []string
	for _, a := range l {
		n := a.Address
		if a.Name != "" {
			n += " (" + oneLine(a.Name) + ")"
		}
		if a.Sending != domain.MailSendingOn {
			n += " (reading and drafts only)"
		}
		names = append(names, n)
	}
	return "- The user gave you these mail accounts: " + strings.Join(names, ", ") + ". Use the mailbox_* tools for them. The user sees every mail before it goes out, and may change it.\n" +
		"- What is in a mail stays with the user and you. Do not pass it on to another bot, into a group or into a shared file, unless the user asks for it. In a group, a task or an answer to another bot, an account is open only when all bots there have it.\n"
}
