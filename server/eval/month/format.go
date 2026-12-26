package month

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	attrRe = regexp.MustCompile(`([a-z]+)=("[^"]*"|\S+)`)
	timeRe = regexp.MustCompile(`^d(\d+) (\d\d):(\d\d)$`)
)

// Block is one entry of a script: a line `#kind word word name="value"` and
// the text below it. The scripts of eval/life have the same form.
type Block struct {
	Line  int
	Kind  string
	Words []string // the words that are no attribute
	Attr  map[string]string
	Body  string
}

// Blocks divides a script. Lines that start with // are remarks.
func Blocks(src string) []*Block {
	var out []*Block
	for i, l := range strings.Split(src, "\n") {
		switch {
		case strings.HasPrefix(l, "//"):
		case strings.HasPrefix(l, "#"):
			b := &Block{Line: i + 1, Attr: map[string]string{}}
			for _, m := range attrRe.FindAllStringSubmatch(l, -1) {
				b.Attr[m[1]] = strings.Trim(m[2], `"`)
			}
			w := strings.Fields(attrRe.ReplaceAllString(l, " "))
			b.Kind, b.Words = strings.TrimPrefix(w[0], "#"), w[1:]
			out = append(out, b)
		case len(out) > 0:
			out[len(out)-1].Body += l + "\n"
		}
	}
	for _, b := range out {
		b.Body = strings.TrimSpace(b.Body)
	}
	return out
}

// DayTime reads "d3 14:00"; day 1 is start.
func DayTime(start time.Time, v string) (time.Time, error) {
	m := timeRe.FindStringSubmatch(v)
	if m == nil {
		return time.Time{}, fmt.Errorf("%q is not a time like \"d3 14:00\"", v)
	}
	d, _ := strconv.Atoi(m[1])
	h, _ := strconv.Atoi(m[2])
	min, _ := strconv.Atoi(m[3])
	return time.Date(start.Year(), start.Month(), start.Day()+d-1, h, min, 0, 0, start.Location()), nil
}
