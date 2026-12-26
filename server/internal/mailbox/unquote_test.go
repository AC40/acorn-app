package mailbox

import "testing"

func TestUnquote(t *testing.T) {
	for in, want := range map[string]string{
		"Gr=C3=BC=C3=9Fe":            "Grüße",
		"one =\r\ntwo":               "one two",
		"a=3Db":                      "a=b",
		"see x?a=zz&b=1 and =C3=BC":  "see x?a=zz&b=1 and ü",
		"spaces  \r\nnext\r\n":       "spaces\r\nnext\r\n",
		"end =":                      "end ",
		"100% = all\nof it =20\nend": "100% = all\nof it  \nend",
		"low=c3=bc":                  "lowü",
	} {
		if got := string(decodeTransfer([]byte(in), "Quoted-Printable")); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
