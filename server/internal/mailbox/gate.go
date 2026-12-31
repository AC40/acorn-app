package mailbox

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
)

const (
	maxLine         = 32 << 20
	maxLiteral      = 128 << 20
	maxPerCommand   = 256 << 20
	maxAnswers      = 10_000_000
	maxValues       = 3_000_000
	maxFlagValues   = 50_000_000
	literalCost     = 10
	bytesPerValue   = 48
	literalPiece    = 1 << 20
	signInQuestions = 8
)

var (
	errTooMuch error = tooMuch{}
	errGoodbye       = errors.New("the mail server ended the connection")
	errClosed        = errors.New("the connection is closed")
)

type tooMuch struct{}

func (tooMuch) Error() string        { return "the mail server sent more than Acorn takes at once" }
func (tooMuch) Is(target error) bool { return target == ErrUnreachable }

const readyLine = "* OK [CAPABILITY IMAP4rev1] ready\r\n"

const goAheadForAWaitingWriter = "+ \r\n"

type gate struct {
	net.Conn
	g      *guard
	in     *bufio.Reader
	out    [][]byte
	opened chan struct{}

	mu      sync.Mutex
	over    error
	bye     string
	bytes   int64
	answers int
	values  int
	asks    int
	waits   bool
	sending int64
	typed   []byte
}

func newGate(nc net.Conn, g *guard) *gate {
	return &gate{Conn: nc, g: g, in: bufio.NewReader(nc), out: [][]byte{[]byte(readyLine)}, opened: make(chan struct{}), values: maxValues}
}

func (g *gate) open() { close(g.opened) }

func (g *gate) greeting() error {
	line, err := g.line()
	if err != nil {
		return err
	}
	tag, rest, _ := bytes.Cut(line, []byte(" "))
	if kind, _ := statusOf(rest); string(tag) != "*" || kind != "OK" && kind != "PREAUTH" {
		return errors.New("this is no greeting")
	}
	return nil
}

func (g *gate) startTLS(ctx context.Context, conf *tls.Config) error {
	const tag = "acorn"
	if _, err := io.WriteString(g.Conn, tag+" STARTTLS\r\n"); err != nil {
		return err
	}
	for {
		if err := g.count(); err != nil {
			return err
		}
		line, err := g.line()
		if err != nil {
			return err
		}
		got, rest, _ := bytes.Cut(line, []byte(" "))
		if string(got) != tag {
			continue
		}
		if kind, text := statusOf(rest); kind != "OK" {
			return errors.New(clipLine(string(text)))
		}
		break
	}
	if g.in.Buffered() > 0 {
		return errors.New("the server goes on without it")
	}
	tc := tls.Client(g.Conn, conf)
	if err := tc.HandshakeContext(ctx); err != nil {
		return err
	}
	g.Conn = tc
	g.in.Reset(tc)
	return nil
}

func (g *gate) begin(asks, values int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.bytes, g.answers, g.values, g.asks, g.waits = 0, 0, values, asks, false
}

func (g *gate) ended() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.over != nil
}

func (g *gate) goodbye() (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.bye, errors.Is(g.over, errGoodbye)
}

func (g *gate) flooded() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return errors.Is(g.over, errTooMuch)
}

func (g *gate) end(err error) (cause error, writerWaits bool) {
	g.mu.Lock()
	if g.over == nil {
		g.over = err
	}
	cause, writerWaits, g.waits = g.over, g.waits, false
	g.mu.Unlock()
	g.g.Conn.Close()
	return cause, writerWaits
}

func (g *gate) Close() error {
	g.end(errClosed)
	return nil
}

func (g *gate) Read(b []byte) (int, error) {
	for len(g.out) == 0 {
		<-g.opened
		if err := g.next(); err != nil {
			cause, writerWaits := g.end(err)
			if !writerWaits {
				return 0, cause
			}
			g.out = [][]byte{[]byte(goAheadForAWaitingWriter)}
		}
	}
	n := copy(b, g.out[0])
	if g.out[0] = g.out[0][n:]; len(g.out[0]) == 0 {
		g.out[0] = nil
		g.out = g.out[1:]
	}
	return n, nil
}

func (g *gate) Write(b []byte) (int, error) {
	g.mu.Lock()
	if g.over != nil {
		defer g.mu.Unlock()
		return 0, g.over
	}
	g.follow(b)
	g.mu.Unlock()
	n, err := g.Conn.Write(b)
	if err != nil {
		g.mu.Lock()
		g.waits = false
		g.mu.Unlock()
		g.end(err)
	}
	return n, err
}

func (g *gate) follow(b []byte) {
	n := min(int64(len(b)), g.sending)
	g.sending -= n
	g.typed = append(g.typed, b[n:]...)
	g.typed = g.typed[max(0, len(g.typed)-40):]
	if !bytes.HasSuffix(g.typed, []byte("\r\n")) {
		return
	}
	if size, _, ok := literalAtEnd(trimLine(g.typed)); ok {
		g.waits, g.sending, g.typed = true, size, nil
	}
}

func (g *gate) mayAsk() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case g.waits:
		g.waits = false
	case g.asks > 0:
		g.asks--
	default:
		return false
	}
	return true
}

func (g *gate) next() error {
	if err := g.count(); err != nil {
		return err
	}
	line, err := g.line()
	if err != nil {
		return err
	}
	tag, rest, _ := bytes.Cut(line, []byte(" "))
	if string(tag) == "+" {
		if g.mayAsk() {
			g.out = append(g.out, slicesOf("+ ", rest, "\r\n"))
		}
		return nil
	}
	untagged := string(tag) == "*"
	kind, text := statusOf(rest)
	switch {
	case kind == "BYE" && untagged:
		g.mu.Lock()
		g.bye = string(text)
		g.mu.Unlock()
		return errGoodbye
	case (kind == "OK" || kind == "NO" || kind == "BAD") && plainTag(tag):
		if !untagged {
			g.mu.Lock()
			g.asks = 0
			g.mu.Unlock()
		}
		g.out = append(g.out, writeStatus(string(tag), kind, text))
		return nil
	case kind != "":
		return nil
	}
	a, err := g.withLiterals(rest)
	if err != nil || !untagged {
		return err
	}
	out, err := a.write()
	g.mu.Lock()
	g.values -= a.count
	g.mu.Unlock()
	g.out = append(g.out, out...)
	return err
}

func (g *gate) withLiterals(line []byte) (*answer, error) {
	g.mu.Lock()
	a := &answer{in: line, most: min(g.values, maxValues)}
	g.mu.Unlock()
	for {
		size, _, ok := literalAtEnd(line)
		if !ok {
			return a, nil
		}
		if a.count += literalCost + int(size/bytesPerValue); size > maxLiteral || a.count > a.most {
			return nil, errTooMuch
		}
		if err := g.spend(size); err != nil {
			return nil, err
		}
		var l literal
		for left := size; left > 0; {
			piece := make([]byte, min(left, literalPiece))
			if _, err := io.ReadFull(g.in, piece); err != nil {
				return nil, err
			}
			l.pieces, left = append(l.pieces, piece), left-int64(len(piece))
		}
		l.size = size
		a.literals = append(a.literals, l)
		var err error
		if line, err = g.line(); err != nil {
			return nil, err
		}
		if len(a.in)+len(line) > maxLine {
			return nil, errTooMuch
		}
		a.in = append(append(a.in, '\n'), line...)
	}
}

func (g *gate) line() ([]byte, error) {
	var line []byte
	for {
		part, err := g.in.ReadSlice('\n')
		if len(line)+len(part) > maxLine {
			return nil, errTooMuch
		}
		if err := g.spend(int64(len(part))); err != nil {
			return nil, err
		}
		line = append(line, part...)
		if err == nil {
			return trimLine(line), nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return nil, err
		}
	}
}

func (g *gate) spend(n int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.bytes += n; g.bytes > maxPerCommand {
		return errTooMuch
	}
	return g.over
}

func (g *gate) count() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.answers++; g.answers > maxAnswers {
		return errTooMuch
	}
	return g.over
}

func statusOf(rest []byte) (kind string, text []byte) {
	word, text, _ := bytes.Cut(bytes.TrimLeft(rest, " "), []byte(" "))
	if len(word) > len("PREAUTH") {
		return "", nil
	}
	switch kind = strings.ToUpper(string(word)); kind {
	case "OK", "NO", "BAD", "BYE", "PREAUTH":
		return kind, text
	}
	return "", nil
}

func plainTag(tag []byte) bool {
	if string(tag) == "*" {
		return true
	}
	for _, c := range tag {
		if (c < '0' || c > '9') && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && c != '-' && c != '_' {
			return false
		}
	}
	return len(tag) > 0
}

func trimLine(b []byte) []byte {
	return bytes.TrimSuffix(bytes.TrimSuffix(b, []byte("\n")), []byte("\r"))
}

func slicesOf(before string, b []byte, after string) []byte {
	out := make([]byte, 0, len(before)+len(b)+len(after))
	return append(append(append(out, before...), b...), after...)
}
