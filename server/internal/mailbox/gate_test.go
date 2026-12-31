package mailbox

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"
	"github.com/emersion/go-imap/responses"

	"acorn/internal/mailbox/mailtest"
)

type wire struct {
	net.Conn
	r io.Reader
}

func (w wire) Read(b []byte) (int, error)  { return w.r.Read(b) }
func (w wire) Write(b []byte) (int, error) { return len(b), nil }
func (w wire) Close() error                { return nil }
func (w wire) SetDeadline(time.Time) error { return nil }

func gateTo(r io.Reader) *gate {
	nc := wire{r: r}
	g := newGate(nc, &guard{Conn: nc})
	g.out = nil
	g.open()
	return g
}

func passed(t testing.TB, r io.Reader) string {
	t.Helper()
	b, _ := io.ReadAll(gateTo(r))
	return string(b)
}

func within(t *testing.T, d time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(d):
		buf := make([]byte, 1<<20)
		t.Fatalf("%s does not end\n%s", what, buf[:runtime.Stack(buf, true)])
	}
}

func nothingStays(t *testing.T) {
	t.Helper()
	var left []string
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		buf := make([]byte, 4<<20)
		left = slices.DeleteFunc(strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n"), func(s string) bool {
			return !strings.Contains(s, "go-imap/client.") && !strings.Contains(s, "go-imap/responses.") && !strings.Contains(s, "mailbox.(*Conn)")
		})
		if len(left) == 0 {
			return
		}
	}
	t.Fatalf("%d goroutines stay:\n%s", len(left), strings.Join(left, "\n\n"))
}

func takesTheNextLine(line string) bool {
	return !strings.HasSuffix(line, "\n") || strings.Contains(line, "{5}") || strings.HasSuffix(line, "}\r\n")
}

func normalFault(err error) bool {
	var no *StatusError
	return err == nil || lineBroke(err) || errors.As(err, &no) || errors.Is(err, ErrNoFolder) || errors.Is(err, ErrGone) || errors.Is(err, ErrLeftBehind)
}

func useAll(t *testing.T, a Account, uid uint32) (failed error) {
	c, err := Dial(t.Context(), a)
	if err != nil {
		return err
	}
	defer c.Close()
	stop := make(chan struct{})
	time.AfterFunc(30*time.Millisecond, func() { close(stop) })
	for _, step := range []func() error{
		func() error { _, err := c.Folders(); return err },
		func() error { return c.Create("Kept") },
		func() error { _, err := c.Open("INBOX", true); return err },
		func() error { _, err := c.Search(imap.NewSearchCriteria()); return err },
		func() error { _, _, err := c.Messages([]uint32{uid}); return err },
		func() error { return c.Flags(1, func(uint32, []string) {}) },
		func() error { return c.SetFlag([]uint32{uid}, imap.FlaggedFlag, true) },
		func() error {
			_, err := c.Append("Drafts", nil, time.Now(), []byte("Subject: x\r\n\r\nx {3}\r\n"))
			return err
		},
		func() error { return c.Idle(stop) },
		func() error { return c.Move([]uint32{uid}, "Trash") },
		c.Noop,
	} {
		if err := step(); err != nil && failed == nil {
			failed = err
		}
		if c.in.ended() {
			return failed
		}
	}
	return failed
}

func TestOddLinesAtEveryMoment(t *testing.T) {
	moments := []string{mailtest.InsteadOfGreeting, mailtest.AfterGreeting, "CAPABILITY", "LOGIN", "LIST", "CREATE", "SELECT", "UID SEARCH", "UID FETCH", "UID STORE", "APPEND",
		mailtest.WhileIdle, "UID MOVE", "NOOP", "LOGOUT"}
	t.Run("at", func(t *testing.T) {
		for _, moment := range moments {
			t.Run(moment, func(t *testing.T) {
				t.Parallel()
				oddLinesAt(t, moment)
			})
		}
	})
	nothingStays(t)
}

func oddLinesAt(t *testing.T, moment string) {
	s := mailtest.New(t)
	u := s.User("me@x.test", "pw")
	a := imapOf(s, "me@x.test", "pw")
	for i, line := range mailtest.Malformed {
		uid := u.Put("INBOX", mailtest.Mail(fmt.Sprint(i), "a@x.test", "me@x.test", "Hello", "text"))
		made := s.Trouble(moment, func(c net.Conn) {
			mailtest.Say(line)(c)
			if takesTheNextLine(line) {
				time.AfterFunc(100*time.Millisecond, func() { c.Close() })
			}
		})
		within(t, 20*time.Second, fmt.Sprintf("%.60q", line), func() {
			if err := useAll(t, a, uid); !normalFault(err) {
				t.Errorf("%.60q: %v", line, err)
			}
		})
		select {
		case <-made:
		case <-time.After(5 * time.Second):
			t.Fatalf("%.60q was not sent", line)
		}
		within(t, 20*time.Second, "the next connection", func() {
			c, err := Dial(t.Context(), a)
			if err != nil {
				t.Errorf("after %.60q: %v", line, err)
				return
			}
			defer c.Close()
			id := u.Put("Sent", mailtest.Mail(fmt.Sprint(i), "a@x.test", "me@x.test", "Next", "text"))
			if _, err := c.Open("Sent", false); err != nil {
				t.Errorf("after %.60q: %v", line, err)
			}
			if ms, _, err := c.Messages([]uint32{id}); err != nil || len(ms) != 1 || ms[0].Subject != "Next" {
				t.Errorf("after %.60q: %v %v", line, ms, err)
			}
		})
	}
}

func TestAConnectionThatEndsDuringALiteral(t *testing.T) {
	s := mailtest.New(t)
	s.User("me@x.test", "pw")
	a := imapOf(s, "me@x.test", "pw")
	long := []byte("Subject: x\r\n\r\n" + strings.Repeat("text\r\n", 2000))
	for name, f := range map[string]func(net.Conn){
		"cut":     func(c net.Conn) { c.Close() },
		"goodbye": mailtest.Say("* BYE See you\r\n"),
	} {
		c := dialTest(t, a)
		s.Trouble("APPEND", f)
		within(t, 10*time.Second, name, func() {
			if _, err := c.Append("Drafts", nil, time.Now(), long); !lineBroke(err) {
				t.Errorf("%s: %v", name, err)
			}
		})
		c.Close()
	}
	a.Password = "pä"
	s.Trouble("LOGIN", func(c net.Conn) { c.Close() })
	within(t, 10*time.Second, "sign-in", func() {
		if _, err := Dial(t.Context(), a); !errors.Is(err, ErrUnreachable) {
			t.Errorf("%v", err)
		}
	})
	nothingStays(t)
}

type deafWire struct{ wire }

func (deafWire) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestAnswersThatComeWhileTheQuestionFails(t *testing.T) {
	for range 300 {
		nc := deafWire{wire{r: endless("* 1 FETCH (UID 1 FLAGS ())\r\n")}}
		g := &guard{Conn: nc}
		in := newGate(nc, g)
		cl, err := client.New(in)
		if err != nil {
			t.Fatal(err)
		}
		cl.ErrorLog = discardMailText
		c := &Conn{c: cl, g: g, in: in}
		in.open()
		if err := c.Flags(1, func(uint32, []string) {}); !errors.Is(err, ErrUnreachable) {
			t.Fatalf("%v", err)
		}
	}
	nothingStays(t)
}

func TestAServerThatFallsSilent(t *testing.T) {
	before := silence
	silence = 200 * time.Millisecond
	defer func() { silence = before }()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = io.WriteString(c, "* OK ready\r\n")
		signedIn := false
		for in := bufio.NewScanner(c); in.Scan(); {
			tag, cmd, _ := strings.Cut(in.Text(), " ")
			if signedIn {
				continue
			}
			signedIn = strings.HasPrefix(cmd, "LOGIN")
			_, _ = io.WriteString(c, tag+" OK done\r\n")
		}
	}()
	within(t, 10*time.Second, "the sign-in", func() {
		if _, err := Dial(t.Context(), Account{Address: "me@x.test", Password: "pw", Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, Security: "none"}); !errors.Is(err, ErrUnreachable) {
			t.Errorf("%v", err)
		}
	})
	nothingStays(t)
}

func TestSmallPiecesDoNotHoldAConnection(t *testing.T) {
	here, there := net.Pipe()
	defer there.Close()
	go func() {
		for {
			if _, err := there.Write([]byte("* OK still here\r\n")); err != nil {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	g := &guard{Conn: here}
	g.within(time.Second, 200*time.Millisecond)
	within(t, 10*time.Second, "reading", func() { _, _ = io.Copy(io.Discard, g) })
	here2, there2 := net.Pipe()
	defer there2.Close()
	go func() { _, _ = io.Copy(there2, endless("250-more\r\n")) }()
	g = &guard{Conn: here2}
	g.atMost(1000)
	if n, err := io.Copy(io.Discard, g); !errors.Is(err, errTooMuch) || n > 1000 {
		t.Fatalf("%d %v", n, err)
	}
}

type endless string

func (e endless) Read(b []byte) (n int, err error) {
	for n+len(e) <= len(b) {
		n += copy(b[n:], e)
	}
	return n, nil
}

func TestWithoutEnd(t *testing.T) {
	for name, r := range map[string]io.Reader{
		"a line":            endless("xxxxxxxx"),
		"a list":            io.MultiReader(strings.NewReader("* "), endless("(")),
		"unknown answers":   endless("* X\r\n"),
		"known answers":     endless("* 1 EXISTS\r\n"),
		"questions":         endless("+ go\r\n"),
		"literals":          io.MultiReader(strings.NewReader("* 1 FETCH (UID 1 BODY[] "), endless("{0}\r\n")),
		"values":            io.MultiReader(strings.NewReader("* SEARCH"), strings.NewReader(strings.Repeat(" 1", maxValues)), strings.NewReader("\r\n")),
		"lists":             io.MultiReader(strings.NewReader("* FLAGS ("), strings.NewReader(strings.Repeat("()", maxValues)), strings.NewReader(")\r\n")),
		"two big literals":  io.MultiReader(strings.NewReader(fmt.Sprintf("* 1 FETCH (X {%d}\r\n", maxLiteral/2)), io.LimitReader(endless("x"), maxLiteral/2), strings.NewReader(fmt.Sprintf(" Y {%d}\r\n", maxLiteral))),
		"too big a literal": io.MultiReader(strings.NewReader(fmt.Sprintf("* 1 FETCH (UID 1 BODY[] {%d}\r\n", maxLiteral+1)), endless("x")),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := gateTo(r)
			g.answers = maxAnswers - 1000
			if _, err := io.Copy(io.Discard, struct{ io.Reader }{g}); !errors.Is(err, errTooMuch) {
				t.Errorf("%v", err)
			}
		})
	}
}

func TestABigSearchArrivesWhole(t *testing.T) {
	const hits = 1_000_000
	in := bytes.NewBufferString("* SEARCH")
	for i := range hits {
		fmt.Fprint(in, " ", 4_000_000_000+i)
	}
	in.WriteString("\r\n")
	resp, err := imap.ReadResp(imap.NewReader(bufio.NewReader(gateTo(in))))
	if err != nil {
		t.Fatal(err)
	}
	r := &searchRes{}
	if err := r.Handle(resp); err != nil || len(r.ids) != hits || r.ids[hits-1] != 4_000_000_000+hits-1 {
		t.Fatalf("%v, %d hits", err, len(r.ids))
	}
}

func answering(t *testing.T, answer func(cmd string) string) Account {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.WriteString(c, "* OK ready\r\n")
				for in := bufio.NewScanner(c); in.Scan(); {
					tag, cmd, _ := strings.Cut(in.Text(), " ")
					_, _ = io.WriteString(c, answer(cmd)+tag+" OK done\r\n")
				}
			}()
		}
	}()
	return Account{Address: "me@x.test", Password: "pw", Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, Security: "none"}
}

func TestAFileIsNeverCut(t *testing.T) {
	beforeFetch, beforeWhole := maxFetch, maxWhole
	defer func() { maxFetch, maxWhole = beforeFetch, beforeWhole }()
	const file = "0123456789=\r\n0123456789"
	mail := "Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\n\r\ntext\r\n--b\r\nContent-Type: application/pdf\r\n\r\n" + file + "\r\n--b--\r\n"
	alone := false
	c := dialTest(t, answering(t, func(cmd string) string {
		name, rest, _ := strings.Cut(cmd, "BODY.PEEK[")
		path, rest, _ := strings.Cut(rest, "]<0.")
		n, _ := strconv.Atoi(strings.TrimRight(rest, ">)"))
		body := map[string]string{"": mail, "2": file}[path]
		if name == cmd || path != "" && !alone {
			return ""
		}
		body = body[:min(n, len(body))]
		return fmt.Sprintf("* 1 FETCH (UID 1 BODY[%s]<0> {%d}\r\n%s)\r\n", path, len(body), body)
	}))
	f := File{Path: "2", Encoding: "quoted-printable", Size: len(file)}
	for _, x := range []struct {
		alone        bool
		fetch, whole int
		tooBig       bool
	}{
		{true, len(file) + 1, 1, false},
		{true, len(file), 1000, true},
		{true, len(file) - 5, 1000, true},
		{false, 1000, len(mail) + 1, false},
		{false, 1000, len(mail), true},
		{false, 1000, len(mail) - 15, true},
		{false, 1000, 60, true},
	} {
		alone, maxFetch, maxWhole = x.alone, x.fetch, x.whole
		got, err := c.File(1, f, 1000)
		if x.tooBig != errors.Is(err, ErrTooBig) || !x.tooBig && (err != nil || string(got) != "01234567890123456789") {
			t.Errorf("%+v: %q %v", x, got, err)
		}
	}
}

func TestTooMuchIsSaidPlainly(t *testing.T) {
	plain := func(err error) {
		t.Helper()
		if !lineBroke(err) || err.Error() != "the mail server sent more than Acorn takes at once" {
			t.Errorf("%v", err)
		}
	}
	c := dialTest(t, answering(t, func(cmd string) string {
		if strings.HasPrefix(cmd, "UID SEARCH") {
			return fmt.Sprintf("* 1 FETCH (UID 1 BODY[] {%d}\r\n", maxLiteral+1)
		}
		return ""
	}))
	_, err := c.Search(imap.NewSearchCriteria())
	plain(err)
	plain(c.Noop())
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		if c, err := l.Accept(); err == nil {
			_, _ = io.Copy(c, endless("220-more\r\n"))
			c.Close()
		}
	}()
	plain(CheckSMTP(t.Context(), Account{Address: "me@x.test", Password: "pw", Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, Security: "none"}))
}

func TestManyAnswersStaySmallTogether(t *testing.T) {
	const mails = 20
	each := "* 1 FETCH (UID %d FLAGS (" + strings.Repeat("a ", maxValues/mails) + "))\r\n"
	c := dialTest(t, answering(t, func(cmd string) string {
		if !strings.HasPrefix(cmd, "UID FETCH") {
			return ""
		}
		var b strings.Builder
		for i := range mails {
			fmt.Fprintf(&b, each, i+1)
		}
		return b.String()
	}))
	n := 0
	if err := c.Flags(2, func(_ uint32, flags []string) { n += len(flags) }); err != nil || n != (mails-1)*(maxValues/mails) {
		t.Fatalf("%d flags, %v", n, err)
	}
	if c.in.values != maxValues {
		t.Fatalf("%d values are left for the next command", c.in.values)
	}
	if _, _, err := c.Messages([]uint32{1}); !errors.Is(err, errTooMuch) {
		t.Fatalf("%v", err)
	}
}

func TestABigLiteralIsNotTakenOnTrust(t *testing.T) {
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	passed(t, strings.NewReader(fmt.Sprintf("* 1 FETCH (UID 1 BODY[] {%d}\r\nabc", maxLiteral)))
	runtime.ReadMemStats(&b)
	if n := b.TotalAlloc - a.TotalAlloc; n > 8<<20 {
		t.Fatalf("%d bytes for three", n)
	}
}

func TestABigMailArrivesWhole(t *testing.T) {
	big := bytes.Repeat([]byte("0123456789abcde\n"), 40<<20/16)
	in := io.MultiReader(strings.NewReader(fmt.Sprintf("* 1 FETCH (UID 7 BODY[] {%d}\r\n", len(big))), bytes.NewReader(big), strings.NewReader(" FLAGS (\\Seen))\r\n"))
	resp, err := imap.ReadResp(imap.NewReader(bufio.NewReader(gateTo(in))))
	if err != nil {
		t.Fatal(err)
	}
	_, fields, _ := imap.ParseNamedResp(resp)
	m := &imap.Message{}
	if err := m.Parse(fields[1].([]any)); err != nil || m.Uid != 7 || !slices.Equal(m.Flags, []string{"\\Seen"}) || !bytes.Equal(section(m, &imap.BodySectionName{}), big) {
		t.Fatalf("%v, UID %d, flags %q", err, m.Uid, m.Flags)
	}
}

func TestUnusualAnswersStayUsable(t *testing.T) {
	for in, want := range map[string]string{
		"* 5 EXISTS\r\n":                            `* "5" "EXISTS"`,
		"* 5 exists \n":                             `* "5" "exists"`,
		"*  5  EXISTS\r\n":                          `* "5" "EXISTS"`,
		"* SEARCH\r\n":                              `* "SEARCH"`,
		"* SEARCH 1 2 \r\n":                         `* "SEARCH" "1" "2"`,
		"* LIST (\\Sent) NIL Sent\r\n":              `* "LIST" ("\\Sent") NIL "Sent"`,
		"* LIST () \"\\\\\" [Gmail]/All\r\n":        `* "LIST" () "\\" "[Gmail]/All"`,
		"* LIST () \"/\" {3}\r\na\"b\r\n":           "* \"LIST\" () \"/\" {3}\r\na\"b",
		"* 1 FETCH (FLAGS (odd] $x[ \\Seen ))\r\n":  `* "1" "FETCH" ("FLAGS" ("odd]" "$x[" "\\Seen"))`,
		"* 1 FETCH (UID 5 BODY[HEADER] NIL)\r\n":    `* "1" "FETCH" ("UID" "5" "BODY[HEADER]" NIL)`,
		"* 1 FETCH (BODY[1.2]<0> \"NIL\")\r\n":      `* "1" "FETCH" ("BODY[1.2]<0>" "NIL")`,
		"* 1 FETCH (X (a \"b\\c\")(d))\r\n":         `* "1" "FETCH" ("X" ("a" "b\\c") ("d"))`,
		"* 1 FETCH (BODY[HEADER.FIELDS (A)] x)\r\n": `* "1" "FETCH" ("BODY[HEADER.FIELDS (A)]" "x")`,
		"a1 ok\r\n":                                 "a1 OK ",
		"a1 OK [READ-ONLY] done\r\n":                `a1 OK ["READ-ONLY"] done`,
		"* OK [PERMANENTFLAGS (a \\*)] x\r\n":       `* OK ["PERMANENTFLAGS" ("a" "\\*")] x`,
		"* OK [UIDNEXT 5]\r\n":                      `* OK ["UIDNEXT" "5"] `,
		"a1 NO [broken text\r\n":                    "a1 NO  [broken text",
		"* ID (\"name\" \"x\")\r\n":                 "",
		"* XLIST whatever\r\n":                      "",
		"* STATUS INBOX (MESSAGES 1)\r\n":           "",
		"+ idling\r\n":                              "",
	} {
		if want != "" {
			want += "\r\n"
		}
		for how, r := range map[string]io.Reader{"at once": strings.NewReader(in), "byte by byte": iotest.OneByteReader(strings.NewReader(in))} {
			if got := passed(t, r); got != want {
				t.Errorf("%q, %s: %q, want %q", in, how, got, want)
			}
		}
	}
}

func TestEncryptionThatStartsWithOddLines(t *testing.T) {
	s := mailtest.New(t)
	s.User("me@x.test", "pw")
	hs := httptest.NewTLSServer(nil)
	defer hs.Close()
	roots := x509.NewCertPool()
	roots.AddCert(hs.Certificate())
	for name, c := range map[string]struct {
		before, after string
		works         bool
	}{
		"odd lines before":   {"* EXISTS\r\n* 1 FETCH\r\n* (((\r\n", "", true},
		"more after the yes": {"", "* CAPABILITY IMAP4rev1\r\n", false},
	} {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			nc, err := l.Accept()
			if err != nil {
				return
			}
			defer nc.Close()
			_, _ = io.WriteString(nc, "* OK ready\r\n")
			tag := make([]byte, len("acorn STARTTLS\r\n"))
			_, _ = io.ReadFull(nc, tag)
			_, _ = io.WriteString(nc, c.before+"acorn OK go on\r\n"+c.after)
			in, err := net.Dial("tcp", net.JoinHostPort(s.Host, strconv.Itoa(s.IMAPPort)))
			if err != nil {
				return
			}
			defer in.Close()
			rest := bufio.NewReader(in)
			_, _ = rest.ReadString('\n')
			tc := tls.Server(nc, &tls.Config{Certificates: hs.TLS.Certificates})
			go func() { _, _ = io.Copy(in, tc); in.Close() }()
			_, _ = io.Copy(tc, rest)
		}()
		a := Account{Address: "me@x.test", Password: "pw", Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, Security: "starttls", roots: roots}
		within(t, 10*time.Second, name, func() {
			conn, err := Dial(t.Context(), a)
			if err == nil {
				conn.Close()
			}
			if (err == nil) != c.works || err != nil && !errors.Is(err, ErrUnreachable) {
				t.Errorf("%s: %v", name, err)
			}
		})
		l.Close()
	}
}

func TestLongHeadersAreReadQuickly(t *testing.T) {
	raw := []byte("Subject: a\r\n" + strings.Repeat(" b\r\n", 500_000) + "To: c\r\n")
	within(t, 10*time.Second, "the header", func() {
		if h := HeaderMap(raw); len(h.Get("Subject")) != 1_000_001 || h.Get("To") != "c" {
			t.Errorf("%d %q", len(h.Get("Subject")), h.Get("To"))
		}
	})
}

func FuzzAnswers(f *testing.F) {
	for _, l := range mailtest.Malformed {
		f.Add([]byte(l))
	}
	for _, l := range []string{
		"* 1 FETCH (UID 1 FLAGS (\\Seen) INTERNALDATE \"04-May-2026 10:00:00 +0000\" BODY[HEADER] {14}\r\nSubject: x\r\n\r\n BODYSTRUCTURE (\"text\" \"plain\" (\"charset\" \"utf-8\") NIL NIL \"7bit\" 5 1))\r\n",
		"* 1 FETCH (UID 1 BODYSTRUCTURE ((\"text\" \"html\" NIL NIL NIL \"base64\" 5 1)(\"image\" \"png\" (\"name\" \"=?utf-8?q?a?=\") NIL NIL \"base64\" 9 NIL (\"attachment\" (\"filename\" \"a\"))) \"mixed\" (\"boundary\" \"b\") NIL NIL))\r\n",
		"* OK [UIDNEXT 5] x\r\na1 OK [APPENDUID 1 2] done\r\n",
	} {
		f.Add([]byte(l))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		clean := passed(t, bytes.NewReader(data))
		if again := passed(t, iotest.OneByteReader(bytes.NewReader(data))); len(data) < 5000 && again != clean {
			t.Fatalf("other pieces, other answers: %q %q", clean, again)
		}
		rest := bufio.NewReader(strings.NewReader(clean))
		all, _ := imap.ParseSeqSet("1:*")
		for r := imap.NewReader(rest); ; {
			if _, err := rest.Peek(1); err != nil {
				break
			}
			resp, err := imap.ReadResp(r)
			if err != nil {
				t.Fatalf("the library does not read %q: %v", clean, err)
			}
			mails, folders := make(chan *imap.Message, 1), make(chan *imap.MailboxInfo, 1)
			for _, h := range []responses.Handler{&responses.Fetch{Messages: mails, SeqSet: all, Uid: true}, &responses.List{Mailboxes: folders},
				&selectRes{Select: responses.Select{Mailbox: &imap.MailboxStatus{Items: map[imap.StatusItem]any{}}}}, &searchRes{}, capabilityRes{}, &flagsRes{each: func(uint32, []string) {}}} {
				_ = h.Handle(resp)
			}
			select {
			case m := <-mails:
				if b := section(m, &imap.BodySectionName{Peek: true}); b != nil {
					ParseMessage(b)
				}
				if m.BodyStructure != nil {
					text, _ := fromStructure(m.BodyStructure, "").sort()
					join(text)
				}
			default:
			}
		}
		nc := wire{r: strings.NewReader("")}
		g := newGate(wire{r: bytes.NewReader(data)}, &guard{Conn: nc})
		c, err := client.New(g)
		if err != nil {
			t.Fatal(err)
		}
		updates := make(chan client.Update)
		c.ErrorLog, c.Updates = discardMailText, updates
		c.SetState(imap.SelectedState, &imap.MailboxStatus{Items: map[imap.StatusItem]any{}})
		g.open()
		for {
			select {
			case <-updates:
				continue
			case <-c.LoggedOut():
			}
			break
		}
	})
}

func FuzzMessage(f *testing.F) {
	for _, o := range odd {
		f.Add([]byte(o.raw))
	}
	for _, s := range []string{"", ":", " x\r\n", "\r\n\r\n", "Content-Type: multipart/mixed; boundary=\"\"\r\n\r\n--", "Content-Type: text/html\r\n\r\n" + strings.Repeat("<b>", 600),
		"Subject: =?x?b?=\r\nTo: <<>>,\"\r\nReferences: <\r\n\r\n=", "Content-Transfer-Encoding: quoted-printable\r\n\r\n=\r\n=4", "Content-Transfer-Encoding: base64\r\n\r\nA"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(_ *testing.T, raw []byte) {
		m := ParseMessage(raw)
		_ = m.Event("INBOX")
		for _, file := range m.Files {
			_, _ = findPart(readParts(raw, ""), file.Path)
		}
	})
}
