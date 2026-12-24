package channels

import (
	"fmt"
	"html"
	"unicode/utf16"

	"acorn/internal/domain"
)

// personKeyboard has no "Always allow": the request needs a person each time.
func personKeyboard(id string, allow bool) *tgKeyboard {
	row := []tgButton{{Text: "Deny", CallbackData: "ap:" + id + ":d"}}
	if allow {
		row = append([]tgButton{{Text: "Allow once", CallbackData: "ap:" + id + ":o"}}, row...)
	}
	return &tgKeyboard{InlineKeyboard: [][]tgButton{row}}
}

// telegramTextLimit leaves room below Telegram's 4096 for the other lines.
const telegramTextLimit = 3400

// outgoingApproval is the card of a mail or message in the user's name. It
// shows recipients and the whole text. A text that does not fit into one
// Telegram message can only be allowed in Acorn, where all of it is shown.
func outgoingApproval(botName string, r domain.ApprovalRequest) (string, *tgKeyboard, bool) {
	body := domain.Deref(r.Preview)
	head := fmt.Sprintf("🔐 <b>%s</b> wants to: %s", html.EscapeString(botName), html.EscapeString(r.Title))
	fits := len(utf16.Encode([]rune(body))) <= telegramTextLimit
	if !fits {
		body = domain.Truncate(body, 1500)
	}
	text := head + "\n<blockquote>" + html.EscapeString(body) + "</blockquote>"
	if !fits {
		text += "\nThe text is longer. Open Acorn to read all of it and to allow it."
	}
	return text, personKeyboard(r.ID, fits), false
}
