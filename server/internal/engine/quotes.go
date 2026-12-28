package engine

import (
	"context"
	"fmt"
	"path"
	"strings"

	"acorn/internal/domain"
)

const (
	MaxQuotes         = 20
	quoteCommentRunes = 4000
)

type QuoteInput struct {
	ItemID  string             `json:"itemId"`
	File    *domain.QuotedFile `json:"file"`
	Quote   string             `json:"quote"`
	Comment string             `json:"comment"`
}

func (m MessageInput) Empty() bool {
	if strings.TrimSpace(m.Text) != "" || len(m.Attachments) > 0 {
		return false
	}
	for _, q := range m.Quotes {
		if strings.TrimSpace(q.Comment) != "" {
			return false
		}
	}
	return true
}

func (e *Engine) quoteRefs(ctx context.Context, bot domain.Bot, in []QuoteInput) ([]domain.Quote, error) {
	if len(in) > MaxQuotes {
		return nil, fmt.Errorf("%w: at most %d quotes in one message", ErrBadReply, MaxQuotes)
	}
	var out []domain.Quote
	for _, q := range in {
		text := strings.Trim(q.Quote, "\r\n")
		if strings.TrimSpace(text) == "" {
			return nil, fmt.Errorf("%w: a quote has no text", ErrBadReply)
		}
		quote := domain.Quote{Comment: domain.Truncate(strings.TrimSpace(q.Comment), quoteCommentRunes)}
		if q.File != nil {
			f := *q.File
			if f.Path == "" || f.Root != "shared" && !strings.HasPrefix(f.Root, "bot:") {
				return nil, fmt.Errorf("%w: the quoted file has no path", ErrBadReply)
			}
			if f.FromLine < 1 {
				return nil, fmt.Errorf("%w: the quoted lines have no number", ErrBadReply)
			}
			f.ToLine = max(f.FromLine, f.ToLine)
			f.Name = path.Base(f.Path)
			quote.File = &f
			quote.Quote = domain.Truncate(text, ReplyPartRunes)
			quote.Excerpt = domain.Truncate(oneLine(text), replyExcerptRunes)
			quote.Author = domain.Author{Type: domain.AuthorSystem}
		} else {
			ref, err := e.replyRef(ctx, bot, q.ItemID, text)
			if err != nil {
				return nil, err
			}
			if ref == nil {
				return nil, fmt.Errorf("%w: a quote needs an itemId or a file", ErrBadReply)
			}
			quote.ReplyRef = *ref
		}
		out = append(out, quote)
	}
	return out, nil
}

func (e *Engine) quoteLines(ctx context.Context, bot domain.Bot, quotes []domain.Quote) string {
	if len(quotes) == 0 {
		return ""
	}
	var b strings.Builder
	if len(quotes) == 1 {
		b.WriteString("[The user quotes a passage")
	} else {
		fmt.Fprintf(&b, "[The user quotes %d passages", len(quotes))
	}
	b.WriteString(". Their comment on a passage stands below it.\n")
	for i, q := range quotes {
		from := ""
		if q.File != nil {
			from = q.File.Lines() + " of " + e.fileLine(ctx, bot, domain.Mention{Kind: domain.MentionFile,
				ID: q.File.Root + ":" + q.File.Path, Label: q.File.Name})
		} else {
			from = fmt.Sprintf("%s (#%d)", e.authorPhrase(ctx, bot, q.Author), q.Seq)
		}
		fmt.Fprintf(&b, "\n%d. From %s:\n", i+1, from)
		for _, line := range strings.Split(q.Quote, "\n") {
			b.WriteString("> " + line + "\n")
		}
		if q.Comment != "" {
			b.WriteString("Comment: " + q.Comment + "\n")
		}
	}
	b.WriteString("]\n\n")
	return b.String()
}

func quotedBots(quotes []domain.Quote, members map[string]bool) []string {
	var out []string
	seen := map[string]bool{}
	for _, q := range quotes {
		id := domain.Deref(q.Author.ID)
		if q.File == nil && q.Author.Type == domain.AuthorBot && members[id] && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (e *Engine) sentBefore(ctx context.Context, threadID, clientID string) (domain.Item, bool) {
	if clientID == "" {
		return domain.Item{}, false
	}
	it, err := e.Store.ItemByClient(ctx, threadID, clientID)
	return it, err == nil
}
