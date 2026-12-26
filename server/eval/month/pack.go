package month

import (
	"bytes"
	"compress/gzip"
	"embed"
	"encoding/base64"
	"fmt"
	"io"
	"io/fs"
	"strings"
)

//go:embed sets
var sets embed.FS

// Load reads a set.
func Load(name string) (*Script, error) {
	src, err := ReadSet(sets, name, ".month")
	if err != nil {
		return nil, err
	}
	return Parse(src)
}

// ReadSet returns the text of a set of a test. The held set is stored packed,
// so that nobody reads it by accident while working on Acorn.
func ReadSet(sets fs.FS, name, ext string) (string, error) {
	if b, err := fs.ReadFile(sets, "sets/"+name+ext); err == nil {
		return string(b), nil
	}
	b, err := fs.ReadFile(sets, "sets/"+name+".packed")
	if err != nil {
		return "", fmt.Errorf("there is no set %q: %w", name, err)
	}
	return Unpack(b)
}

// Pack makes a set unreadable for a quick look or a search through the
// repository. It is no secret: whoever wants to can unpack it.
func Pack(src string) []byte {
	var b bytes.Buffer
	z, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	_, _ = z.Write([]byte(src))
	_ = z.Close()
	text := base64.StdEncoding.EncodeToString(b.Bytes())
	var out strings.Builder
	for len(text) > 100 {
		out.WriteString(text[:100] + "\n")
		text = text[100:]
	}
	out.WriteString(text + "\n")
	return []byte(out.String())
}

// Unpack reads what Pack wrote.
func Unpack(b []byte) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(b), "\n", ""))
	if err != nil {
		return "", err
	}
	z, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	out, err := io.ReadAll(z)
	return string(out), err
}
