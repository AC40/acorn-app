package channels

import (
	"context"
	"slices"
	"strings"

	"acorn/internal/domain"
)

// Approval cards in Slack. The text goes into rich text blocks, where nothing a
// bot or a stranger wrote can act as formatting.

// handleSlackPress answers a button press on a card.
func (s *Service) handleSlackPress(ctx context.Context, id string, c *slackClient, p slackPress) {
	r, ok := s.get(id)
	if !ok || !r.Slack.linked(p.User.ID, p.Channel.ID) {
		return // nobody else sees the card
	}
	s.awaitCard(id) // it may be on its way
	msg := s.pressed(ctx, id, place{Chat: p.Channel.ID, Message: p.Message.TS}, p.Actions[0].Value, r.Slack.words())
	if msg != "" && msg != pressDone { // the card itself shows a good end
		_ = c.say(ctx, place{Chat: p.Channel.ID}, msg)
	}
}

// slackRow is how many buttons Slack takes in one block.
const slackRow = 25

func slackButtons(bs []button) (out []any) {
	for row := range slices.Chunk(bs, slackRow) {
		var els []any
		for _, b := range row {
			el := map[string]any{"type": "button", "action_id": b.data, "value": b.data,
				"text": map[string]any{"type": "plain_text", "text": domain.Truncate(b.text, 70)}}
			if b.main {
				el["style"] = "primary"
			}
			els = append(els, el)
		}
		out = append(out, map[string]any{"type": "actions", "elements": els})
	}
	return out
}

// slackKinds are the parts of rich text that stand on lines of their own;
// slackStyles are the looks inside of a line.
var (
	slackKinds  = map[look]string{block: "rich_text_preformatted", quote: "rich_text_quote", longQuote: "rich_text_quote"}
	slackStyles = map[look]string{bold: "bold", italic: "italic", code: "code"}
)

// richBlocks writes a card as a rich text block.
func richBlocks(c *card) []any {
	var out, line []any
	add := func(kind string, els []any) {
		if len(els) > 0 {
			out = append(out, map[string]any{"type": kind, "elements": els})
		}
	}
	for _, s := range c.spans {
		el := map[string]any{"type": "text", "text": s.text}
		if s.look.ownLines() {
			add("rich_text_section", line)
			add(slackKinds[s.look], []any{el})
			line = nil
			continue
		}
		if len(line) == 0 {
			if el["text"] = strings.TrimPrefix(s.text, "\n"); el["text"] == "" { // a new section starts a line
				continue
			}
		}
		if style := slackStyles[s.look]; style != "" {
			el["style"] = map[string]any{style: true}
		}
		line = append(line, el)
	}
	add("rich_text_section", line)
	return []any{map[string]any{"type": "rich_text", "elements": out}}
}
