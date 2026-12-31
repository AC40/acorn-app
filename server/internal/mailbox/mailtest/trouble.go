package mailtest

import (
	"io"
	"net"
	"strings"
)

const (
	InsteadOfGreeting = "greeting"
	AfterGreeting     = "after the greeting"
	WhileIdle         = "IDLE"
)

type trouble struct {
	moment string
	make   func(net.Conn)
	made   chan struct{}
}

func (s *Server) Trouble(moment string, f func(net.Conn)) (made <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trouble = &trouble{moment: moment, make: f, made: make(chan struct{})}
	return s.trouble.made
}

func Say(text string) func(net.Conn) {
	return func(c net.Conn) { _, _ = io.WriteString(c, text) }
}

func (s *Server) interrupt(moment string, c net.Conn) bool {
	s.mu.Lock()
	t := s.trouble
	if t == nil || t.moment != moment {
		s.mu.Unlock()
		return false
	}
	s.trouble = nil
	s.mu.Unlock()
	t.make(c)
	close(t.made)
	return true
}

func verbOf(line []byte) string {
	f := strings.Fields(string(line[:min(len(line), 100)]))
	switch {
	case len(f) < 2:
		return ""
	case len(f) > 2 && strings.EqualFold(f[1], "UID"):
		return "UID " + strings.ToUpper(f[2])
	}
	return strings.ToUpper(f[1])
}

var Malformed = []string{
	"* EXISTS\r\n",
	"* RECENT\r\n",
	"* EXPUNGE\r\n",
	"* FETCH\r\n",
	"* 1 FETCH\r\n",
	"* FETCH 1\r\n",
	"* 1 FETCH NIL\r\n",
	"* 1 FETCH ()\r\n",
	"* 1 FETCH (UID)\r\n",
	"* 1 FETCH (UID 1 \"BODY][\" x)\r\n",
	"* 1 FETCH (UID 1 BODY[{2000000000}] x)\r\n",
	"* 1 FETCH (UID 1 BODY[1.2 x)\r\n",
	"* 1 FETCH (UID 1 FLAGS (\\Seen)\r\n",
	"* 1 FETCH (UID 1 FLAGS (\\Seen)))\r\n",
	"* 1 FETCH (UID 1 BODY[] {5}\r\nab\r\n)\r\n",
	"* 1 FETCH (UID 1 BODY[] {x}\r\n",
	"* 1 FETCH (UID 1 BODY[] {}\r\n",
	"* 1 FETCH (UID 1 BODY[] {99999999999999999999999}\r\n",
	"* 1 FETCH (UID 1 BODYSTRUCTURE ())\r\n",
	"* 1 FETCH (UID 1 BODYSTRUCTURE (()))\r\n",
	"* 1 FETCH (UID 1 BODYSTRUCTURE ((()) \"mixed\" NIL (\"attachment\")))\r\n",
	"* 1 FETCH (UID 1 BODYSTRUCTURE (\"message\" \"rfc822\" NIL NIL NIL \"7bit\" 1 () () 1))\r\n",
	"* 1 FETCH (UID 1 BODYSTRUCTURE (\"message\" \"rfc822\" NIL NIL NIL \"7bit\" 1 (1 2 3) ((\"a\")) 1))\r\n",
	"* 1 FETCH (UID 1 ENVELOPE ())\r\n",
	"* 1 FETCH (UID 1 ENVELOPE (NIL NIL ((NIL NIL)) NIL NIL NIL NIL NIL NIL NIL))\r\n",
	"* 1 FETCH (NIL 1 (a) b)\r\n",
	"* 99999999999 EXISTS\r\n",
	"* -1 EXPUNGE\r\n",
	"* LIST\r\n",
	"* LIST ()\r\n",
	"* LIST () \"/\"\r\n",
	"* LIST NIL NIL NIL\r\n",
	"* LIST ({3}\r\nabc) \"/\" {4}\r\nlost\r\n",
	"* SEARCH x () NIL\r\n",
	"* FLAGS\r\n",
	"* FLAGS NIL\r\n",
	"* STATUS\r\n",
	"* STATUS INBOX\r\n",
	"* CAPABILITY\r\n",
	"* CAPABILITY () NIL\r\n",
	"* OK\r\n",
	"* OK [\r\n",
	"* OK []\r\n",
	"* OK [UIDNEXT]\r\n",
	"* OK [UIDNEXT ()] x\r\n",
	"* OK [UIDVALIDITY NIL] x\r\n",
	"* OK [PERMANENTFLAGS] x\r\n",
	"* OK [UNSEEN {5}\r\n",
	"* NO [(] x\r\n",
	"* PREAUTH again\r\n",
	"* \r\n",
	"*\r\n",
	"\r\n",
	"\n",
	"\r",
	"+\r\n",
	"+ \r\n",
	"+ not base64!\r\n",
	"xyz\r\n",
	"xyz OK\r\n",
	"xyz 1 FETCH\r\n",
	"* \"unfinished\r\n",
	"* 1 FETCH (UID 1 \"\\\r\n",
	"* )\r\n",
	"* ]\r\n",
	"* (((((\r\n",
	"\x00\xff\xfe\r\n",
	"* " + strings.Repeat("(", 100_000) + "\r\n",
	"* 1 FETCH (UID 1 BODYSTRUCTURE " + strings.Repeat("(", 5_000) + strings.Repeat(")", 5_000) + ")\r\n",
	"* 1 FETCH (UID 1 BODY[" + strings.Repeat("(", 50_000) + "] x)\r\n",
	"* BYE\r\n",
	"* BYE Too many connections\r\n",
	"* 1 FETCH (UID 1 BODY[] {4000000000}\r\n",
}
