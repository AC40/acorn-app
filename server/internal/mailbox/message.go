package mailbox

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-message/charset"
	"golang.org/x/text/encoding/charmap"

	"acorn/internal/appevents"
	"acorn/internal/mailtext"
)

const (
	maxHeader  = 200_000
	maxPlain   = 300_000 // bytes fetched of a plain text part
	maxRich    = 800_000 // bytes fetched of an HTML part
	maxMessage = 100_000 // characters kept of a mail
)

// File is a file in a mail.
type File struct {
	// Path is the place in the mail ("2.1").
	Path     string `json:"path"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Encoding string `json:"encoding,omitempty"`
	Size     int    `json:"size"` // as it is in the mail, so about a third more
	// Inline files are pictures inside the text.
	Inline bool `json:"inline,omitempty"`
}

// Message is a mail as Acorn keeps it.
type Message struct {
	UID   uint32
	Flags []string
	At    time.Time // when the server got it
	Size  uint32
	// Key is made of the address-free header block; the same mail has the
	// same key in every folder.
	Key       string
	MessageID string
	InReplyTo string
	Refs      []string
	From, To  []string
	Cc        []string
	ReplyTo   []string
	Subject   string
	Date      time.Time // as written in the mail
	Text      string    // everything, with quoted history
	Cut       bool      // the text is longer than what is kept
	Files     []File
	// Forged: the server that got the mail says that it does not come from
	// where its sender address says (forged).
	Forged bool
}

// Has reports a flag.
func (m Message) Has(flag string) bool {
	return slices.ContainsFunc(m.Flags, func(f string) bool { return strings.EqualFold(f, flag) })
}

// Event is the mail as triggers see it: the new text without history.
func (m Message) Event(folder string) appevents.Mail {
	e := appevents.Mail{ID: m.MessageID, From: strings.Join(m.From, ", "), To: m.To, Cc: m.Cc, Subject: m.Subject, Folder: folder, At: m.At, Forged: m.Forged,
		Text: clip(mailtext.TrimQuoted(m.Text))}
	if e.At.IsZero() {
		e.At = m.Date
	}
	for _, f := range m.Files {
		if !f.Inline {
			e.Attachments = append(e.Attachments, f.Name)
		}
	}
	return e
}

// part is a piece of a mail, from the server's description or from the mail
// itself.
type part struct {
	path       string
	kind       string // "text/plain"
	params     map[string]string
	disp       string
	dispParams map[string]string
	enc        string
	size       int
	kids       []*part
	body       []byte // only when it was read from the mail itself
}

func (p *part) leaf() bool { return !strings.HasPrefix(p.kind, "multipart/") }

func (p *part) name() string {
	for _, m := range []map[string]string{p.dispParams, p.params} {
		for _, k := range []string{"filename", "name"} {
			if v := param(m, k); v != "" {
				return v
			}
		}
	}
	return ""
}

// param reads a parameter, also in the long form for other alphabets
// (filename*0*=utf-8”…).
func param(m map[string]string, key string) string {
	if v := m[key]; v != "" {
		return cleanLine(decodeWords(v))
	}
	var b strings.Builder
	b.WriteString("x/y")
	found := false
	for k, v := range m {
		if strings.HasPrefix(k, key+"*") {
			found = true
			if strings.HasSuffix(k, "*") {
				fmt.Fprintf(&b, "; %s=%s", k, v)
			} else {
				fmt.Fprintf(&b, "; %s=%q", k, v)
			}
		}
	}
	if !found {
		return ""
	}
	if _, ps, err := mime.ParseMediaType(b.String()); err == nil && ps[key] != "" {
		return cleanLine(ps[key])
	}
	return ""
}

func (p *part) attached() bool {
	if p.disp == "attachment" {
		return true
	}
	return p.name() != "" && !strings.HasPrefix(p.kind, "text/")
}

// choice is one stretch of the text, in one or both forms.
type choice struct{ plain, rich *part }

// sort finds the text and the files of a mail.
func (p *part) sort() (text []choice, files []File) {
	switch {
	case p.kind == "multipart/alternative":
		var c choice
		for _, k := range p.kids {
			t, f := k.sort()
			files = append(files, f...)
			for _, x := range t {
				if c.plain == nil {
					c.plain = x.plain
				}
				if c.rich == nil {
					c.rich = x.rich
				}
			}
		}
		if c.plain != nil || c.rich != nil {
			text = append(text, c)
		}
	case !p.leaf():
		for _, k := range p.kids {
			t, f := k.sort()
			text, files = append(text, t...), append(files, f...)
		}
	case (p.kind == "text/plain" || p.kind == "") && !p.attached():
		text = []choice{{plain: p}}
	case p.kind == "text/html" && !p.attached():
		text = []choice{{rich: p}}
	default:
		f := File{Path: p.path, Name: p.name(), Type: p.kind, Encoding: p.enc, Size: p.size}
		f.Inline = p.disp != "attachment" && strings.HasPrefix(p.kind, "image/")
		if f.Name == "" {
			f.Name = unnamed(p.kind, p.path)
		}
		files = []File{f}
	}
	return text, files
}

func unnamed(kind, path string) string {
	ext := map[string]string{"message/rfc822": ".eml", "text/calendar": ".ics", "application/pdf": ".pdf", "image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif"}[kind]
	if ext == "" {
		if l, _ := mime.ExtensionsByType(kind); len(l) > 0 {
			ext = l[0]
		}
	}
	return "file-" + strings.ReplaceAll(path, ".", "-") + ext
}

// pick decides which form of a stretch to read. A short plain part next to a
// long HTML part is mostly "your program cannot show this mail".
func (c choice) pick() (use, other *part) {
	switch {
	case c.plain == nil || c.plain.size == 0:
		return c.rich, nil
	case c.rich == nil:
		return c.plain, nil
	case c.plain.size < 300 && c.rich.size > 3000:
		return c.rich, c.plain
	}
	return c.plain, c.rich
}

func (p *part) text(raw []byte) string {
	s := decodeCharset(decodeTransfer(raw, p.enc), p.params["charset"])
	if p.kind == "text/html" {
		return mailtext.Whole(s)
	}
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}

func fromStructure(bs *imap.BodyStructure, path string) *part {
	p := &part{path: path, kind: strings.ToLower(bs.MIMEType + "/" + bs.MIMESubType), params: lower(bs.Params), disp: strings.ToLower(bs.Disposition),
		dispParams: lower(bs.DispositionParams), enc: strings.ToLower(bs.Encoding), size: int(bs.Size)}
	for i, k := range bs.Parts {
		n := strconv.Itoa(i + 1)
		if path != "" {
			n = path + "." + n
		}
		p.kids = append(p.kids, fromStructure(k, n))
	}
	if p.leaf() && path == "" {
		p.path = "1"
	}
	return p
}

func lower(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[strings.ToLower(k)] = v
	}
	return out
}

// Messages reads mails of the open folder without marking them as read. A
// mail the server cannot hand over is named in failed; the others come.
func (c *Conn) Messages(uids []uint32) (out []Message, failed []uint32, err error) {
	if len(uids) == 0 {
		return nil, nil, nil
	}
	head := &imap.BodySectionName{BodyPartName: imap.BodyPartName{Specifier: imap.HeaderSpecifier}, Peek: true}
	type entry struct {
		m    Message
		tree *part
	}
	got := map[uint32]*entry{}
	var bad error
	ferr := c.fetch(uidSet(uids), []imap.FetchItem{imap.FetchUid, imap.FetchFlags, imap.FetchInternalDate, imap.FetchRFC822Size, imap.FetchBodyStructure, head.FetchItem()}, func(m *imap.Message) {
		h := section(m, head)
		if h == nil || m.BodyStructure == nil {
			return
		}
		e := &entry{m: parseHeader(h), tree: fromStructure(m.BodyStructure, "")}
		e.m.UID, e.m.Flags, e.m.At, e.m.Size = m.Uid, m.Flags, m.InternalDate.UTC(), m.Size
		got[m.Uid] = e
	})
	if ferr != nil {
		if errors.Is(ferr, ErrUnreachable) || errors.Is(ferr, ErrBusy) {
			return nil, nil, ferr
		}
		bad = ferr // one mail the library cannot read ends the answer; the rest goes one by one
		if len(uids) > 1 {
			for _, u := range uids {
				if got[u] != nil {
					continue
				}
				o, f, err := c.Messages([]uint32{u})
				if err != nil {
					return nil, nil, err
				}
				out, failed = append(out, o...), append(failed, f...)
			}
		}
	}

	// The text parts, all mails with the same place in one go.
	want := map[string][]uint32{}
	bodies := map[uint32]map[string][]byte{}
	limit := map[string]int{}
	ask := func(u uint32, p *part) {
		if p == nil || p.size == 0 {
			return
		}
		want[p.path] = append(want[p.path], u)
		n := maxPlain
		if p.kind == "text/html" {
			n = maxRich
		}
		limit[p.path] = max(limit[p.path], n)
	}
	texts := map[uint32][]choice{}
	for u, e := range got {
		texts[u], e.m.Files = e.tree.sort()
		texts[u] = texts[u][:min(len(texts[u]), 8)]
		for _, ch := range texts[u] {
			use, _ := ch.pick()
			ask(u, use)
		}
	}
	load := func() error {
		for path, us := range want {
			b, err := c.parts(us, path, limit[path])
			if err != nil {
				return err
			}
			for u, v := range b {
				if bodies[u] == nil {
					bodies[u] = map[string][]byte{}
				}
				bodies[u][path] = v
			}
		}
		clear(want)
		return nil
	}
	if err := load(); err != nil {
		return nil, nil, err
	}
	// Where the first form is empty the other one has the text.
	for u := range got {
		for _, ch := range texts[u] {
			if use, other := ch.pick(); use != nil && other != nil && strings.TrimSpace(use.text(bodies[u][use.path])) == "" {
				ask(u, other)
			}
		}
	}
	if err := load(); err != nil {
		return nil, nil, err
	}
	for u, e := range got {
		var all []string
		missing := false
		for _, ch := range texts[u] {
			use, other := ch.pick()
			if use == nil {
				continue
			}
			b, ok := bodies[u][use.path]
			missing = missing || !ok && use.size > 0
			t := use.text(b)
			if t == "" && other != nil {
				t = other.text(bodies[u][other.path])
			}
			e.m.Cut = e.m.Cut || use.size > len(b) && len(b) >= maxPlain
			if t != "" {
				all = append(all, t)
			}
		}
		if missing { // the server does not hand out single parts: read it whole
			if raw, err := c.Raw(u, maxRich); err == nil {
				w := ParseMessage(raw)
				e.m.Text, e.m.Files, e.m.Cut = w.Text, w.Files, w.Cut
				out = append(out, e.m)
				continue
			} else if errors.Is(err, ErrUnreachable) || errors.Is(err, ErrBusy) {
				return nil, nil, err
			}
		}
		e.m.setText(strings.Join(all, "\n\n"))
		out = append(out, e.m)
	}
	if bad != nil && len(uids) == 1 && len(got) == 0 {
		raw, err := c.Raw(uids[0], maxRich)
		if err != nil {
			if errors.Is(err, ErrUnreachable) || errors.Is(err, ErrBusy) {
				return nil, nil, err
			}
			return nil, uids, nil
		}
		m := ParseMessage(raw)
		m.UID = uids[0]
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b Message) int { return int(int64(a.UID) - int64(b.UID)) })
	return out, failed, nil
}

func (m *Message) setText(s string) {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", ""))
	if r := []rune(s); len(r) > maxMessage {
		s, m.Cut = string(r[:maxMessage]), true
	}
	m.Text = s
}

func section(m *imap.Message, sec *imap.BodySectionName) []byte {
	body := m.GetBody(sec)
	if body == nil {
		for _, b := range m.Body { // some servers name the section another way
			body = b
		}
	}
	if body == nil {
		return nil
	}
	b, _ := io.ReadAll(body)
	return b
}

// parts reads one part of several mails, as it is in the mail.
func (c *Conn) parts(uids []uint32, path string, limit int) (map[uint32][]byte, error) {
	sec := &imap.BodySectionName{Peek: true, Partial: []int{0, limit}}
	for _, n := range strings.Split(path, ".") {
		if i, err := strconv.Atoi(n); err == nil {
			sec.Path = append(sec.Path, i)
		}
	}
	out := map[uint32][]byte{}
	err := c.fetch(uidSet(uids), []imap.FetchItem{imap.FetchUid, sec.FetchItem()}, func(m *imap.Message) {
		if b := section(m, sec); b != nil {
			out[m.Uid] = b
		}
	})
	if err != nil && !errors.Is(err, ErrUnreachable) && !errors.Is(err, ErrBusy) {
		err = nil // the caller reads what is missing in another way
	}
	return out, err
}

// ErrGone: the mail is no longer at this place.
var ErrGone = errors.New("the mail is not there any more")

// Raw reads the start of a mail of the open folder (limit 0 = all of it).
func (c *Conn) Raw(uid uint32, limit int) ([]byte, error) {
	sec := &imap.BodySectionName{Peek: true}
	if limit > 0 {
		sec.Partial = []int{0, limit}
	}
	var out []byte
	err := c.fetch(uidSet([]uint32{uid}), []imap.FetchItem{imap.FetchUid, sec.FetchItem()}, func(m *imap.Message) { out = section(m, sec) })
	if err == nil && out == nil {
		err = ErrGone
	}
	return out, err
}

// ErrTooBig: a file is over the limit.
var ErrTooBig = errors.New("the file is too big")

// File reads a file of a mail of the open folder.
func (c *Conn) File(uid uint32, f File, limit int) ([]byte, error) {
	if f.Size > limit/3*4+limit/10 {
		return nil, ErrTooBig
	}
	b, err := c.parts([]uint32{uid}, f.Path, maxFetch)
	if err != nil {
		return nil, err
	}
	raw, ok := b[uid]
	if !ok {
		whole, err := c.Raw(uid, 0)
		if err != nil {
			return nil, err
		}
		if raw, ok = findPart(readParts(whole, ""), f.Path); !ok {
			return nil, ErrGone
		}
	}
	out := decodeTransfer(raw, f.Encoding)
	if len(out) > limit {
		return nil, ErrTooBig
	}
	return out, nil
}

func findPart(p *part, path string) ([]byte, bool) {
	if p.leaf() {
		return p.body, p.path == path
	}
	for _, k := range p.kids {
		if b, ok := findPart(k, path); ok {
			return b, true
		}
	}
	return nil, false
}

// ParseMessage reads a whole mail. A mail that is cut off or broken gives
// what can be read of it.
func ParseMessage(raw []byte) Message {
	head, _ := splitHeader(raw)
	m := parseHeader(head)
	text, files := readParts(raw, "").sort()
	m.Files = files
	var all []string
	for _, ch := range text[:min(len(text), 8)] {
		use, other := ch.pick()
		if use == nil {
			continue
		}
		t := use.text(use.body)
		if t == "" && other != nil {
			t = other.text(other.body)
		}
		if t != "" {
			all = append(all, t)
		}
	}
	m.setText(strings.Join(all, "\n\n"))
	if len(headerMap(head)) == 0 && m.Text == "" {
		m.setText(decodeCharset(raw, ""))
	}
	return m
}

func splitHeader(raw []byte) (head, body []byte) {
	for _, sep := range []string{"\r\n\r\n", "\n\n"} {
		if i := bytes.Index(raw, []byte(sep)); i >= 0 {
			return raw[:i+len(sep)], raw[i+len(sep):]
		}
	}
	return raw, nil
}

// readParts takes a mail apart without the help of the server.
func readParts(raw []byte, path string) *part {
	head, body := splitHeader(raw)
	return partOf(headerMap(head), body, path, 0)
}

func partOf(h textproto.MIMEHeader, body []byte, path string, depth int) *part {
	p := &part{path: path, kind: "text/plain", enc: strings.ToLower(strings.TrimSpace(h.Get("Content-Transfer-Encoding"))), size: len(body), body: body}
	if v := h.Get("Content-Type"); v != "" {
		k, ps, err := mime.ParseMediaType(v)
		if k == "" || err != nil && !errors.Is(err, mime.ErrInvalidMediaParameter) {
			k, _, _ = strings.Cut(strings.ToLower(v), ";")
		}
		if strings.Contains(k, "/") {
			p.kind, p.params = strings.TrimSpace(k), ps
		}
	}
	if v := h.Get("Content-Disposition"); v != "" {
		d, ps, _ := mime.ParseMediaType(v)
		p.disp, p.dispParams = strings.ToLower(d), ps
	}
	if !p.leaf() && p.params["boundary"] != "" && depth < 10 {
		r := multipart.NewReader(bytes.NewReader(body), p.params["boundary"])
		for i := 1; i <= 200; i++ {
			q, err := r.NextRawPart()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(q)
			n := strconv.Itoa(i)
			if path != "" {
				n = path + "." + n
			}
			p.kids = append(p.kids, partOf(q.Header, b, n, depth+1))
		}
		p.body = nil
	}
	if p.leaf() && path == "" {
		p.path = "1"
	}
	return p
}

// headerMap reads header lines and skips what is no header.
func headerMap(raw []byte) textproto.MIMEHeader {
	h := textproto.MIMEHeader{}
	key := ""
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(nil, 4<<20)
	for sc.Scan() {
		l := strings.TrimRight(sc.Text(), "\r")
		if l == "" {
			break
		}
		if (l[0] == ' ' || l[0] == '\t') && key != "" {
			v := h[key]
			v[len(v)-1] += " " + strings.TrimSpace(l)
			continue
		}
		k, v, ok := strings.Cut(l, ":")
		if k = strings.TrimSpace(k); !ok || k == "" || strings.ContainsAny(k, " \t") {
			key = ""
			continue
		}
		key = textproto.CanonicalMIMEHeaderKey(k)
		h[key] = append(h[key], strings.TrimSpace(v))
	}
	return h
}

var msgID = regexp.MustCompile(`<([^<>\s]{1,900})>`)

func ids(v string) (out []string) {
	for _, m := range msgID.FindAllStringSubmatch(v, 100) {
		out = append(out, m[1])
	}
	return out
}

func parseHeader(raw []byte) Message {
	sum := sha256.Sum256(bytes.TrimSpace(raw))
	h := headerMap(raw)
	m := Message{Key: hex.EncodeToString(sum[:])}
	if l := ids(h.Get("Message-Id")); len(l) > 0 {
		m.MessageID = l[0]
	} else {
		m.MessageID = strings.Trim(cleanLine(h.Get("Message-Id")), "<>")
	}
	if l := ids(h.Get("In-Reply-To")); len(l) > 0 {
		m.InReplyTo = l[0]
	}
	m.Refs = ids(h.Get("References"))
	m.Forged = forged(h)
	m.Subject = cleanLine(decodeWords(h.Get("Subject")))
	m.Date, _ = mail.ParseDate(h.Get("Date"))
	m.From, m.To, m.Cc, m.ReplyTo = addresses(h["From"]), addresses(h["To"]), addresses(h["Cc"]), addresses(h["Reply-To"])
	return m
}

// dmarcFail is how a mail server notes that a mail failed the rules that the
// owner of the sender's domain has made.
var dmarcFail = regexp.MustCompile(`(?i)\bdmarc\s*=\s*fail\b`)

// comment is a note in brackets in such a header.
var comment = regexp.MustCompile(`\([^()]*\)`)

// forged reads what the user's mail server found out about the sender. Only a
// "fail" is used: a sender can put a header with a "pass" into the mail.
func forged(h textproto.MIMEHeader) bool {
	return slices.ContainsFunc(h["Authentication-Results"], func(v string) bool {
		return dmarcFail.MatchString(comment.ReplaceAllString(v, " "))
	})
}

var words = &mime.WordDecoder{CharsetReader: func(cs string, in io.Reader) (io.Reader, error) {
	b, err := io.ReadAll(in)
	return strings.NewReader(decodeCharset(b, cs)), err
}}

func decodeWords(s string) string {
	if !utf8.ValidString(s) {
		s = decodeCharset([]byte(s), "")
	}
	if d, err := words.DecodeHeader(s); err == nil {
		return d
	}
	return s
}

func cleanLine(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToValidUTF8(s, "\uFFFD"), func(r rune) bool { return r < ' ' || r == ' ' || r == 0x7f }), " ")
}

func addresses(lines []string) (out []string) {
	for _, v := range lines {
		if !utf8.ValidString(v) {
			v = decodeCharset([]byte(v), "")
		}
		list, err := (&mail.AddressParser{WordDecoder: words}).ParseList(v)
		if err != nil {
			if v = cleanLine(decodeWords(v)); v != "" {
				out = append(out, v)
			}
			continue
		}
		for _, a := range list {
			if a.Name == "" {
				out = append(out, a.Address)
			} else {
				out = append(out, cleanLine(a.Name)+" <"+a.Address+">")
			}
		}
	}
	return out
}

// AddressOf takes the bare address out of "Anna <anna@example.com>".
func AddressOf(s string) string {
	if a, err := mail.ParseAddress(s); err == nil {
		return a.Address
	}
	if i, j := strings.LastIndexByte(s, '<'), strings.LastIndexByte(s, '>'); i >= 0 && j > i {
		return strings.TrimSpace(s[i+1 : j])
	}
	return strings.TrimSpace(s)
}

// decodeTransfer undoes base64 and quoted-printable. Broken input gives what
// can be read.
func decodeTransfer(b []byte, enc string) []byte {
	switch strings.ToLower(strings.TrimSpace(enc)) {
	case "base64":
		clean := make([]byte, 0, len(b))
		for _, c := range b {
			if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/' {
				clean = append(clean, c)
			}
		}
		if len(clean)%4 == 1 {
			clean = clean[:len(clean)-1]
		}
		out := make([]byte, base64.RawStdEncoding.DecodedLen(len(clean)))
		n, _ := base64.RawStdEncoding.Decode(out, clean)
		return out[:n]
	case "quoted-printable":
		r := bytes.NewReader(b)
		out, err := io.ReadAll(quotedprintable.NewReader(r))
		if err != nil && len(out) < len(b)/4 {
			return b
		}
		return out
	}
	return b
}

// decodeCharset makes UTF-8 of any character set. A set that is missing,
// unknown or wrong is read as UTF-8 when it is valid, else as Windows-1252,
// which gives every byte a letter.
func decodeCharset(b []byte, name string) string {
	name = strings.ToLower(strings.Trim(strings.TrimSpace(name), `"'`))
	switch name {
	case "", "us-ascii", "ascii", "utf-8", "utf8", "unknown-8bit", "x-unknown", "unknown", "default", "ansi_x3.4-1968", "x-user-defined":
	default:
		if r, err := charset.Reader(name, bytes.NewReader(b)); err == nil {
			if out, err := io.ReadAll(r); err == nil {
				return string(out)
			}
		}
	}
	if utf8.Valid(b) {
		return string(b)
	}
	// A text that was cut in the middle of a letter is still UTF-8.
	for i := 1; i <= 3 && i < len(b); i++ {
		if utf8.Valid(b[:len(b)-i]) {
			return string(b[:len(b)-i])
		}
	}
	if name == "utf-8" || name == "utf8" {
		if bad := strings.Count(strings.ToValidUTF8(string(b), "\uFFFD"), "\uFFFD"); bad*50 < len(b) {
			return strings.ToValidUTF8(string(b), "\uFFFD")
		}
	}
	out, _ := charmap.Windows1252.NewDecoder().Bytes(b)
	return string(out)
}
