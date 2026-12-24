package channels

import (
	"bufio"
	"html"
	"net/mail"
	"net/textproto"
	"regexp"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/mailtext"
)

// recipientHeaders are the headers that may name the address a mail was
// delivered to.
var recipientHeaders = []string{"To", "Cc", "Bcc", "Delivered-To", "X-Original-To", "Envelope-To", "X-Envelope-To",
	"X-Delivered-To", "X-Rcpt-To", "X-Forwarded-To", "Original-Recipient", "Resent-To", "Resent-Cc", "X-Apparently-To"}

// parseHeaders reads a raw header block.
func parseHeaders(raw string) textproto.MIMEHeader {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.TrimRight(raw, "\n") + "\n\n"
	r := textproto.NewReader(bufio.NewReader(strings.NewReader(raw)))
	h, _ := r.ReadMIMEHeader()
	return h
}

var addrRe = regexp.MustCompile(`[A-Za-z0-9._%+\-=!#$&'*/?^{|}~]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)

// addressesIn finds the email addresses in header values (lowercase).
func addressesIn(values ...string) []string {
	var out []string
	for _, v := range values {
		v = html.UnescapeString(v)
		if list, err := mail.ParseAddressList(v); err == nil {
			for _, a := range list {
				out = append(out, strings.ToLower(a.Address))
			}
			continue
		}
		for _, m := range addrRe.FindAllString(v, -1) {
			out = append(out, strings.ToLower(strings.Trim(m, ".")))
		}
	}
	return out
}

// matchesAddress reports whether addr matches one of the patterns: an
// address (case-insensitive) or a glob such as "bot+*@example.com".
func matchesAddress(addr string, patterns []string) bool {
	addr = strings.ToLower(strings.TrimSpace(addr))
	// bot+news@example.com also counts as bot@example.com.
	base := addr
	if at := strings.LastIndexByte(addr, '@'); at > 0 {
		if plus := strings.IndexByte(addr[:at], '+'); plus > 0 {
			base = addr[:plus] + addr[at:]
		}
	}
	for _, p := range patterns {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "" {
			continue
		}
		if p == addr || p == base || (strings.ContainsAny(p, "*?") && approvals.Glob(p, addr)) {
			return true
		}
	}
	return false
}

func anyMatches(addrs, patterns []string) bool {
	for _, a := range addrs {
		if matchesAddress(a, patterns) {
			return true
		}
	}
	return false
}

func htmlToText(h string) string { return mailtext.FromHTML(h) }
func trimQuoted(t string) string { return mailtext.TrimQuoted(t) }

// emailPreview is the body shown on an email approval card.
func emailPreview(input []byte) string {
	var in struct {
		Subject string `json:"subject"`
		Text    string `json:"text"`
	}
	if jsonUnmarshal(string(input), &in) != nil {
		return ""
	}
	if in.Subject != "" {
		return "Subject: " + in.Subject + "\n\n" + in.Text
	}
	return in.Text
}

// textToHTML wraps plain text for a mail body that Zoho sends as HTML.
func textToHTML(t string) string {
	return "<div>" + strings.ReplaceAll(html.EscapeString(t), "\n", "<br>") + "</div>"
}
