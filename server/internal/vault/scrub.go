package vault

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// MinScrubLen is the shortest secret value that is scrubbed. Shorter values
// would replace common text; they are still never sent to a model by Acorn.
const MinScrubLen = 4

// minEncodedLen is the shortest encoded form (base64 core, hex) that is
// scrubbed, to avoid replacing random short runs inside other data.
const minEncodedLen = 6

// Replacement returns the text that replaces a secret value.
func Replacement(name string) string { return "[secret:" + name + "]" }

// Scrubber replaces secret values, and common encoded forms of them, with
// [secret:NAME]. It is safe for concurrent use.
type Scrubber struct {
	pats     []pattern
	replacer *strings.Replacer
	maxLen   int
}

type pattern struct {
	text string
	name string
}

// NewScrubber builds a scrubber for name → value. Empty values and values
// shorter than MinScrubLen are ignored.
func NewScrubber(secrets map[string]string) *Scrubber {
	seen := map[string]bool{}
	var pats []pattern
	add := func(text, name string, min int) {
		if len(text) < min || seen[text] {
			return
		}
		seen[text] = true
		pats = append(pats, pattern{text, name})
	}
	names := make([]string, 0, len(secrets))
	for n := range secrets {
		names = append(names, n)
	}
	sort.Strings(names) // stable output when two secrets share a value
	for _, name := range names {
		v := secrets[name]
		if len(v) < MinScrubLen {
			continue
		}
		for _, f := range Variants(v) {
			min := MinScrubLen
			if f != v {
				min = minEncodedLen
			}
			add(f, name, min)
		}
	}
	// Longest first so a longer form wins over a shorter one it contains.
	sort.SliceStable(pats, func(i, j int) bool { return len(pats[i].text) > len(pats[j].text) })
	s := &Scrubber{pats: pats}
	args := make([]string, 0, 2*len(pats))
	for _, p := range pats {
		args = append(args, p.text, Replacement(p.name))
		if len(p.text) > s.maxLen {
			s.maxLen = len(p.text)
		}
	}
	s.replacer = strings.NewReplacer(args...)
	return s
}

// Variants returns the forms of v that are scrubbed: the raw value, JSON and
// HTML escaped, URL encoded (query and path, upper and lower case hex), hex,
// and base64 (standard and URL alphabets, with and without padding, at every
// byte alignment, so the value is found inside a longer base64 text too).
func Variants(v string) []string {
	out := []string{v}
	if b, err := json.Marshal(v); err == nil {
		out = append(out, string(b[1:len(b)-1]))
	}
	// json.Marshal escapes <, >, & as < etc. Also add the form without
	// that HTML escaping.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) == nil {
		s := strings.TrimSpace(buf.String())
		out = append(out, s[1:len(s)-1])
	}
	out = append(out, html.EscapeString(v))
	q := url.QueryEscape(v)
	p := url.PathEscape(v)
	out = append(out, q, p, lowerHexEscapes(q), lowerHexEscapes(p), strings.ReplaceAll(q, "+", "%20"))
	out = append(out, hex.EncodeToString([]byte(v)), strings.ToUpper(hex.EncodeToString([]byte(v))))
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
		out = append(out, enc.EncodeToString([]byte(v)))
		out = append(out, base64Cores(enc.WithPadding(base64.NoPadding), []byte(v))...)
	}
	return out
}

// base64Cores returns, for each byte offset 0..2 at which v can start inside
// a longer byte stream, the part of the base64 text that depends only on v.
func base64Cores(enc *base64.Encoding, v []byte) []string {
	var out []string
	for k := 0; k < 3; k++ {
		buf := make([]byte, k+len(v))
		copy(buf[k:], v)
		s := enc.EncodeToString(buf)
		// Characters that also hold bits of the k leading bytes.
		drop := 0
		switch k {
		case 1:
			drop = 2
		case 2:
			drop = 3
		}
		// The last character holds bits of following bytes unless the
		// stream ends on a 3-byte boundary.
		end := len(s)
		if (k+len(v))%3 != 0 {
			end--
		}
		if end-drop > 0 {
			out = append(out, s[drop:end])
		}
	}
	return out
}

var hexEscape = regexp.MustCompile(`%[0-9A-F]{2}`)

func lowerHexEscapes(s string) string {
	return hexEscape.ReplaceAllStringFunc(s, strings.ToLower)
}

// Empty reports whether the scrubber has nothing to replace.
func (s *Scrubber) Empty() bool { return s == nil || len(s.pats) == 0 }

// String scrubs one string.
func (s *Scrubber) String(in string) string {
	if s.Empty() || in == "" {
		return in
	}
	return s.replacer.Replace(in)
}

// Bytes scrubs a byte slice.
func (s *Scrubber) Bytes(in []byte) []byte {
	if s.Empty() {
		return in
	}
	return []byte(s.replacer.Replace(string(in)))
}

// Contains reports whether in holds any scrubbed form.
func (s *Scrubber) Contains(in string) bool {
	if s.Empty() {
		return false
	}
	for _, p := range s.pats {
		if strings.Contains(in, p.text) {
			return true
		}
	}
	return false
}

// JSON scrubs every string (and object key) inside a JSON document. The
// result is valid JSON. Escaped forms inside the JSON text are handled
// because each string is decoded before it is scrubbed.
func (s *Scrubber) JSON(raw []byte) ([]byte, error) {
	if s.Empty() || len(raw) == 0 {
		return raw, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	v = s.Value(v)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// Value scrubs every string inside a decoded JSON value (maps, slices,
// strings). Other values are returned unchanged.
func (s *Scrubber) Value(v any) any {
	switch t := v.(type) {
	case string:
		return s.String(t)
	case []any:
		for i := range t {
			t[i] = s.Value(t[i])
		}
		return t
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[s.String(k)] = s.Value(val)
		}
		return out
	default:
		return v
	}
}

// Writer returns a writer that scrubs a stream before it reaches w. A value
// split over two writes is still found: the writer holds back the shortest
// tail that could start a secret. Call Close (or Flush) at the end of the
// stream to write the held-back tail.
func (s *Scrubber) Writer(w io.Writer) *StreamWriter {
	return &StreamWriter{s: s, w: w}
}

// StreamWriter is the writer from Scrubber.Writer.
type StreamWriter struct {
	mu  sync.Mutex
	s   *Scrubber
	w   io.Writer
	buf []byte
}

func (sw *StreamWriter) Write(p []byte) (int, error) {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	if sw.s.Empty() {
		return sw.w.Write(p)
	}
	sw.buf = append(sw.buf, p...)
	out, rest := sw.s.scan(sw.buf, false)
	if len(out) > 0 {
		if _, err := sw.w.Write(out); err != nil {
			return 0, err
		}
	}
	sw.buf = append(sw.buf[:0], rest...)
	return len(p), nil
}

// scan replaces patterns from left to right. When final is false it stops at
// the first position where the remaining input is an unfinished pattern and
// returns that tail as rest, so a value split over two writes is still found.
func (s *Scrubber) scan(b []byte, final bool) (out, rest []byte) {
	out = make([]byte, 0, len(b))
	i := 0
next:
	for i < len(b) {
		for _, p := range s.pats { // longest first
			if p.text[0] != b[i] {
				continue
			}
			if bytes.HasPrefix(b[i:], []byte(p.text)) {
				out = append(out, Replacement(p.name)...)
				i += len(p.text)
				continue next
			}
		}
		if !final {
			for _, p := range s.pats {
				if len(b)-i < len(p.text) && strings.HasPrefix(p.text, string(b[i:])) {
					return out, b[i:]
				}
			}
		}
		out = append(out, b[i])
		i++
	}
	return out, nil
}

// Flush writes the held-back tail.
func (sw *StreamWriter) Flush() error {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	if len(sw.buf) == 0 {
		return nil
	}
	out, _ := sw.s.scan(sw.buf, true)
	sw.buf = sw.buf[:0]
	_, err := sw.w.Write(out)
	return err
}

// Close flushes. It does not close the underlying writer.
func (sw *StreamWriter) Close() error { return sw.Flush() }

// PlaceholderPattern matches {{secret:NAME}}. Spaces inside the braces are
// allowed. NAME is letters, digits, underscore, dash and dot.
var PlaceholderPattern = regexp.MustCompile(`\{\{\s*secret:([A-Za-z0-9_.\-]+)\s*\}\}`)

// Resolver returns the value of a secret.
type Resolver func(ctx context.Context, name string) (string, error)

// PlaceholderNames returns the secret names used in s.
func PlaceholderNames(s string) []string {
	var out []string
	for _, m := range PlaceholderPattern.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	return out
}

// Expand replaces placeholders in s with values from resolve. used maps the
// name of every secret that was put in to its value.
func Expand(ctx context.Context, s string, resolve Resolver, used map[string]string) (string, error) {
	var firstErr error
	out := PlaceholderPattern.ReplaceAllStringFunc(s, func(m string) string {
		if firstErr != nil {
			return m
		}
		name := PlaceholderPattern.FindStringSubmatch(m)[1]
		v, ok := used[name]
		if !ok {
			var err error
			v, err = resolve(ctx, name)
			if err != nil {
				firstErr = &PlaceholderError{Name: name, Err: err}
				return m
			}
			used[name] = v
		}
		return v
	})
	return out, firstErr
}

// ExpandJSON replaces placeholders in every string value (not keys) of a
// JSON document.
func ExpandJSON(ctx context.Context, raw []byte, resolve Resolver, used map[string]string) ([]byte, error) {
	if len(raw) == 0 || !PlaceholderPattern.Match(raw) {
		return raw, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var walk func(any) (any, error)
	walk = func(v any) (any, error) {
		switch t := v.(type) {
		case string:
			return Expand(ctx, t, resolve, used)
		case []any:
			for i := range t {
				r, err := walk(t[i])
				if err != nil {
					return nil, err
				}
				t[i] = r
			}
			return t, nil
		case map[string]any:
			for k := range t {
				r, err := walk(t[k])
				if err != nil {
					return nil, err
				}
				t[k] = r
			}
			return t, nil
		}
		return v, nil
	}
	v, err := walk(v)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// PlaceholderError says which secret could not be resolved.
type PlaceholderError struct {
	Name string
	Err  error
}

func (e *PlaceholderError) Error() string {
	return fmt.Sprintf("secret %s is not available: %v", e.Name, e.Err)
}

func (e *PlaceholderError) Unwrap() error { return e.Err }
