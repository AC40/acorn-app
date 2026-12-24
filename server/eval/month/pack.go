package month

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"io"
	"strings"
)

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
