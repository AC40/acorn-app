package vault

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustKey(t *testing.T) []byte {
	t.Helper()
	k, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSealOpen(t *testing.T) {
	s, err := New(mustKey(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range []string{"", "x", "made-up Password-value!", strings.Repeat("ä", 5000)} {
		c, err := s.Seal([]byte(msg))
		if err != nil {
			t.Fatal(err)
		}
		// A one-byte message can turn up in random ciphertext by chance.
		if len(msg) >= 8 && bytes.Contains(c, []byte(msg)) {
			t.Fatal("ciphertext contains plaintext")
		}
		p, err := s.Open(c)
		if err != nil || string(p) != msg {
			t.Fatalf("open: %q %v", p, err)
		}
	}
	a, _ := s.Seal([]byte("same"))
	b, _ := s.Seal([]byte("same"))
	if bytes.Equal(a, b) {
		t.Fatal("nonce reuse: equal ciphertexts")
	}
}

func TestOpenRejectsTamperAndWrongKey(t *testing.T) {
	s, _ := New(mustKey(t))
	other, _ := New(mustKey(t))
	c, _ := s.Seal([]byte("value"))
	for i := range c {
		bad := bytes.Clone(c)
		bad[i] ^= 0x01
		if _, err := s.Open(bad); err == nil {
			t.Fatalf("tampered byte %d accepted", i)
		}
	}
	if _, err := other.Open(c); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("want ErrWrongKey, got %v", err)
	}
	if _, err := s.Open([]byte{1, 2}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("want ErrCorrupt, got %v", err)
	}
	if _, err := New([]byte("short")); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestLoadKeyFileCreatesWith0600(t *testing.T) {
	t.Setenv(EnvMasterKey, "")
	dir := filepath.Join(t.TempDir(), "data")
	k1, err := LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dir, KeyFileName))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", st.Mode().Perm())
	}
	k2, err := LoadKey(dir)
	if err != nil || !bytes.Equal(k1, k2) {
		t.Fatal("key changed between loads")
	}
	os.Chmod(filepath.Join(dir, KeyFileName), 0o644)
	if _, err := LoadKey(dir); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("world-readable key accepted: %v", err)
	}
}

func TestLoadKeyFromEnv(t *testing.T) {
	k := mustKey(t)
	t.Setenv(EnvMasterKey, base64.StdEncoding.EncodeToString(k))
	dir := t.TempDir()
	got, err := LoadKey(dir)
	if err != nil || !bytes.Equal(got, k) {
		t.Fatalf("env key: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, KeyFileName)); !os.IsNotExist(err) {
		t.Fatal("key file written although env key is set")
	}
	t.Setenv(EnvMasterKey, base64.StdEncoding.EncodeToString([]byte("not a key")))
	if _, err := LoadKey(dir); err == nil {
		t.Fatal("bad env key accepted")
	}
}

func TestRotateKeyFile(t *testing.T) {
	t.Setenv(EnvMasterKey, "")
	dir := t.TempDir()
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	stored := map[string][]byte{}
	for _, v := range []string{"a", "b", "c"} {
		stored[v], _ = s.Seal([]byte("value-" + v))
	}
	// A failing reseal leaves the key unchanged.
	if err := RotateKeyFile(dir, func(k *Keyring) error { return errors.New("db down") }); err == nil {
		t.Fatal("want error")
	}
	if s2, _ := Load(dir); s2.keyID != s.keyID {
		t.Fatal("key changed after failed rotation")
	}
	err = RotateKeyFile(dir, func(k *Keyring) error {
		for n, c := range stored {
			nc, err := Reseal(k, c)
			if err != nil {
				return err
			}
			if k.NeedsReseal(nc) {
				t.Error("still old key")
			}
			stored[n] = nc
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s3, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s3.keyID == s.keyID {
		t.Fatal("key not rotated")
	}
	for n, c := range stored {
		p, err := s3.Open(c)
		if err != nil || string(p) != "value-"+n {
			t.Fatalf("after rotation: %q %v", p, err)
		}
	}
	if _, err := s.Open(stored["a"]); !errors.Is(err, ErrWrongKey) {
		t.Fatal("old key still opens new values")
	}
	m, _ := filepath.Glob(filepath.Join(dir, KeyFileName+".old-*"))
	if len(m) != 1 {
		t.Fatalf("backup files: %v", m)
	}
}

func TestScrubForms(t *testing.T) {
	secret := "made-up Password-value!"
	s := NewScrubber(map[string]string{"DEMO_PASSWORD": secret, "TINY": "ab", "EMPTY": ""})
	rep := "[secret:DEMO_PASSWORD]"
	b64 := base64.StdEncoding.EncodeToString([]byte(secret))
	cases := map[string]string{
		"raw":         "fill('" + secret + "');",
		"twice":       secret + secret,
		"json":        `{"p":"` + secret + `"}`,
		"query":       "https://x/?p=" + url.QueryEscape(secret),
		"query-lower": "https://x/?p=" + url.QueryEscape(secret) + "&x=1",
		"base64":      "Authorization: Basic " + b64,
		"base64url":   base64.URLEncoding.EncodeToString([]byte(secret)),
		"base64-off1": base64.StdEncoding.EncodeToString([]byte("u:" + secret + "xyz")),
		"base64-off2": base64.StdEncoding.EncodeToString([]byte("us:" + secret)),
		"base64-off3": base64.StdEncoding.EncodeToString([]byte("use:" + secret + "!")),
		"hex":         "deadbeef" + hex.EncodeToString([]byte(secret)) + "00",
	}
	for name, in := range cases {
		out := s.String(in)
		if strings.Contains(out, secret) || strings.Contains(out, b64) {
			t.Errorf("%s: value left in %q", name, out)
		}
		if !strings.Contains(out, rep) {
			t.Errorf("%s: no replacement in %q (from %q)", name, out, in)
		}
	}
	if got := s.String("ab cd"); got != "ab cd" {
		t.Errorf("short secret scrubbed: %q", got)
	}
	if got := s.String("nothing here"); got != "nothing here" {
		t.Errorf("changed clean text: %q", got)
	}
}

func TestScrubSpecialChars(t *testing.T) {
	secret := `p"a<s>s&w\o rd/+=`
	s := NewScrubber(map[string]string{"X": secret})
	inputs := []string{
		secret,
		`{"v":"p\"a<s>s&w\\o rd/+="}`,
		`{"v":"p\"a<s>s&w\\o rd/+="}`,
		"p&#34;a&lt;s&gt;s&amp;w\\o rd/+=",
		"?q=p%22a%3Cs%3Es%26w%5Co+rd%2F%2B%3D",
		"?q=p%22a%3Cs%3Es%26w%5Co%20rd%2F%2B%3D",
		"?q=p%22a%3cs%3es%26w%5co+rd%2f%2b%3d",
	}
	for _, in := range inputs {
		if out := s.String(in); !strings.Contains(out, "[secret:X]") || strings.Contains(out, `w\o rd`) {
			t.Errorf("not scrubbed: %q -> %q", in, out)
		}
	}
}

func TestScrubOverlappingSecrets(t *testing.T) {
	s := NewScrubber(map[string]string{"SHORT": "hunter2", "LONG": "hunter2-extended"})
	out := s.String("a hunter2-extended b hunter2 c")
	if out != "a [secret:LONG] b [secret:SHORT] c" {
		t.Fatalf("got %q", out)
	}
}

func TestScrubJSON(t *testing.T) {
	s := NewScrubber(map[string]string{"K": "tok_12345"})
	in := []byte(`{"a":"x tok_12345 y","tok_12345":[1,"tok_12345",{"n":2.50}],"e":"tok_12345"}`)
	out, err := s.JSON(in)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte("tok_12345")) || bytes.Contains(out, []byte(`tok_12345`)) {
		t.Fatalf("left: %s", out)
	}
	if !bytes.Contains(out, []byte("2.50")) {
		t.Fatalf("number changed: %s", out)
	}
}

func TestStreamWriterSplits(t *testing.T) {
	secret := "made-up Password-value!"
	s := NewScrubber(map[string]string{"P": secret, "Q": "abcd", "R": "cdxy"})
	text := "start " + secret + " mid " + secret + secret + " abcdxy end " + base64.StdEncoding.EncodeToString([]byte(secret)) + " tail Super"
	// Every split size, including one byte at a time.
	for chunk := 1; chunk <= len(text); chunk++ {
		var out bytes.Buffer
		w := s.Writer(&out)
		for i := 0; i < len(text); i += chunk {
			j := min(i+chunk, len(text))
			if _, err := w.Write([]byte(text[i:j])); err != nil {
				t.Fatal(err)
			}
		}
		w.Close()
		got := out.String()
		if strings.Contains(got, secret) || strings.Contains(got, "abcd") {
			t.Fatalf("chunk %d: leaked: %q", chunk, got)
		}
		if !strings.HasSuffix(got, " tail Super") || !strings.HasPrefix(got, "start [secret:P]") {
			t.Fatalf("chunk %d: bad output %q", chunk, got)
		}
	}
}

func TestExpandPlaceholders(t *testing.T) {
	calls := 0
	resolve := func(ctx context.Context, name string) (string, error) {
		calls++
		switch name {
		case "PW":
			return `Sup"er\`, nil
		case "USER":
			return "tom", nil
		}
		return "", errors.New("not allowed for this bot")
	}
	used := map[string]string{}
	raw := []byte(`{"text":"{{secret:PW}}","nested":[{"u":"{{ secret:USER }}@{{secret:PW}}"}],"n":1}`)
	out, err := ExpandJSON(context.Background(), raw, resolve, used)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"n":1,"nested":[{"u":"tom@Sup\"er\\"}],"text":"Sup\"er\\"}` {
		t.Fatalf("got %s", out)
	}
	if calls != 2 || len(used) != 2 {
		t.Fatalf("calls %d used %v", calls, used)
	}
	_, err = ExpandJSON(context.Background(), []byte(`{"a":"{{secret:NOPE}}"}`), resolve, map[string]string{})
	var pe *PlaceholderError
	if !errors.As(err, &pe) || pe.Name != "NOPE" {
		t.Fatalf("want PlaceholderError, got %v", err)
	}
	same := []byte(`{"a":"no placeholders"}`)
	if out, _ := ExpandJSON(context.Background(), same, resolve, used); !bytes.Equal(out, same) {
		t.Fatal("changed input without placeholders")
	}
	if names := PlaceholderNames("x {{secret:A}} {{secret:B_2}}"); len(names) != 2 || names[1] != "B_2" {
		t.Fatalf("names %v", names)
	}
}
