package memory

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"acorn/internal/domain"
)

const (
	Root       = "/memories"
	SharedRoot = Root + "/shared"

	MaxFile = 100_000

	maxPath      = 512
	maxView      = 16_000
	snippetLines = 4
	listedLevels = 2
)

type CommandName string

const (
	View       CommandName = "view"
	Create     CommandName = "create"
	StrReplace CommandName = "str_replace"
	Insert     CommandName = "insert"
	Delete     CommandName = "delete"
	Rename     CommandName = "rename"
)

type Command struct {
	Name       CommandName `json:"command"`
	Path       *string     `json:"path"`
	ViewRange  []int       `json:"view_range"`
	FileText   *string     `json:"file_text"`
	OldStr     *string     `json:"old_str"`
	NewStr     *string     `json:"new_str"`
	InsertLine *int        `json:"insert_line"`
	InsertText *string     `json:"insert_text"`
	OldPath    *string     `json:"old_path"`
	NewPath    *string     `json:"new_path"`
}

type Refused string

func (r Refused) Error() string { return string(r) }

func refuse(format string, a ...any) error { return Refused(fmt.Sprintf(format, a...)) }

func toolPath(raw string) (string, bool) {
	if utf8.RuneCountInString(raw) > maxPath || strings.ContainsFunc(raw, func(r rune) bool { return r == '\\' || r == '%' || unicode.IsControl(r) }) {
		return "", false
	}
	path := raw
	if len(path) > 1 {
		path = strings.TrimSuffix(path, "/")
	}
	if path != Root && !strings.HasPrefix(path, Root+"/") {
		return "", false
	}
	for _, part := range strings.Split(path, "/")[1:] {
		if strings.TrimSpace(part) == "" || part == "." || part == ".." {
			return "", false
		}
	}
	return path, true
}

type folder map[string]string

func (files folder) under(dir string) []string {
	var out []string
	for path := range files {
		if strings.HasPrefix(path, dir+"/") {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out
}

func isRoot(path string) bool { return path == Root || path == SharedRoot }

func (files folder) isFolder(path string) bool { return isRoot(path) || len(files.under(path)) > 0 }

func (files folder) has(path string) bool {
	_, ok := files[path]
	return ok
}

func notRoot(path, verb string) error {
	if isRoot(path) {
		return refuse("Error: Cannot %s the %s directory itself", verb, path)
	}
	return nil
}

func (files folder) noFileAbove(path string) error {
	parts := strings.Split(path, "/")
	for end := 3; end < len(parts); end++ {
		if above := strings.Join(parts[:end], "/"); files.has(above) {
			return refuse("Error: The path %s is a file, not a directory", above)
		}
	}
	return nil
}

func fits(path, was, now string) error {
	if n := utf8.RuneCountInString(now); n > MaxFile && n > utf8.RuneCountInString(was) {
		return refuse("Error: File %s would hold %d characters; a memory file holds at most %d", path, n, MaxFile)
	}
	return nil
}

func (c Command) run(files folder) (*Edit, error) {
	missing := func(name string) error {
		return refuse("Error: Parameter `%s` is required for command: %s", name, c.Name)
	}
	valid := func(raw string) (string, error) {
		path, ok := toolPath(raw)
		if !ok {
			return "", refuse("Error: The path %s is not a valid memory path: it starts with %s, with its parts between single slashes, none of them blank, . or ..", raw, Root)
		}
		return path, nil
	}
	if c.Name == Rename {
		if c.OldPath == nil {
			return nil, missing("old_path")
		}
		if c.NewPath == nil {
			return nil, missing("new_path")
		}
		from, err := valid(*c.OldPath)
		if err != nil {
			return nil, err
		}
		to, err := valid(*c.NewPath)
		if err != nil {
			return nil, err
		}
		return files.rename(from, to)
	}
	if !slices.Contains([]CommandName{View, Create, StrReplace, Insert, Delete}, c.Name) {
		return nil, refuse("Error: Unknown command %s: it is view, create, str_replace, insert, delete or rename", c.Name)
	}
	if c.Path == nil {
		return nil, missing("path")
	}
	path, err := valid(*c.Path)
	if err != nil {
		return nil, err
	}
	switch c.Name {
	case View:
		return files.view(path, c.ViewRange)
	case Create:
		if c.FileText == nil {
			return nil, missing("file_text")
		}
		return files.create(path, *c.FileText)
	case StrReplace:
		if c.OldStr == nil {
			return nil, missing("old_str")
		}
		return files.replace(path, *c.OldStr, domain.Deref(c.NewStr))
	case Insert:
		if c.InsertLine == nil {
			return nil, missing("insert_line")
		}
		if c.InsertText == nil {
			return nil, missing("insert_text")
		}
		return files.insert(path, *c.InsertLine, *c.InsertText)
	}
	return files.delete(path)
}

func (files folder) rename(from, to string) (*Edit, error) {
	if err := notRoot(from, "rename"); err != nil {
		return nil, err
	}
	if err := notRoot(to, "rename to"); err != nil {
		return nil, err
	}
	moved := files.under(from)
	if files.has(from) {
		moved = []string{from}
	}
	if len(moved) == 0 {
		return nil, refuse("Error: The path %s does not exist", from)
	}
	if files.has(to) || files.isFolder(to) {
		return nil, refuse("Error: The destination %s already exists", to)
	}
	if strings.HasPrefix(to, from+"/") {
		return nil, refuse("Error: Cannot move %s into itself", from)
	}
	if err := files.noFileAbove(to); err != nil {
		return nil, err
	}
	e := &Edit{Command: Rename, answer: fmt.Sprintf("Successfully renamed %s to %s", from, to), Takes: from + " → " + to}
	for _, path := range moved {
		there := to + strings.TrimPrefix(path, from)
		if _, ok := toolPath(there); !ok {
			return nil, refuse("Error: Renaming %s to %s would put a file at %s, longer than a memory path may be", from, to, there)
		}
		e.changes = append(e.changes, change{from: path, to: there, now: files[path]})
	}
	return e, nil
}

func (files folder) view(path string, lines []int) (*Edit, error) {
	if files.isFolder(path) {
		return &Edit{Command: View, answer: files.listing(path)}, nil
	}
	content, ok := files[path]
	if !ok {
		return nil, refuse("The path %s does not exist. Please provide a valid path.", path)
	}
	text, err := numberedView(content, lines)
	if err != nil {
		return nil, err
	}
	return &Edit{Command: View, answer: fmt.Sprintf("Here's the content of %s with line numbers:\n%s", path, text), Read: content}, nil
}

func (files folder) create(path, text string) (*Edit, error) {
	if err := notRoot(path, "create"); err != nil {
		return nil, err
	}
	if files.has(path) {
		return nil, refuse("Error: File %s already exists", path)
	}
	if files.isFolder(path) {
		return nil, refuse("Error: The path %s is a directory", path)
	}
	if err := files.noFileAbove(path); err != nil {
		return nil, err
	}
	return newEdit(Create, "File created successfully at: "+path, change{to: path, now: text}, text)
}

func (files folder) replace(path, old, text string) (*Edit, error) {
	if err := notRoot(path, "edit"); err != nil {
		return nil, err
	}
	content, ok := files[path]
	if !ok {
		return nil, refuse("Error: The path %s does not exist. Please provide a valid path.", path)
	}
	lines, line, seen := []string{}, 1, 0
	at := -1
	for i := 0; old != ""; i++ {
		n := strings.Index(content[i:], old)
		if n < 0 {
			break
		}
		i += n
		line += strings.Count(content[seen:i], "\n")
		seen, at = i, i
		lines = append(lines, fmt.Sprint(line))
	}
	switch {
	case len(lines) == 0:
		return nil, refuse("No replacement was performed, old_str `%s` did not appear verbatim in %s.", old, path)
	case len(lines) > 1:
		return nil, refuse("No replacement was performed. Multiple occurrences of old_str `%s` in lines: %s. Please ensure it is unique", old, strings.Join(lines, ", "))
	}
	e, err := newEdit(StrReplace, "The memory file has been edited.", change{from: path, to: path, was: content, now: content[:at] + text + content[at+len(old):]}, text)
	if err != nil {
		return nil, err
	}
	e.Read = content
	e.touch(content, at, at+len(old))
	e.snippetFrom = max(1, line-snippetLines)
	e.snippetTo = line + strings.Count(text, "\n") + snippetLines
	return e, nil
}

func (files folder) insert(path string, after int, text string) (*Edit, error) {
	if err := notRoot(path, "edit"); err != nil {
		return nil, err
	}
	content, ok := files[path]
	if !ok {
		return nil, refuse("Error: The path %s does not exist", path)
	}
	lines, end := linesOf(content), ""
	if content == "" || strings.HasSuffix(content, "\n") {
		end = "\n"
	}
	if after < 0 || after > len(lines) {
		return nil, refuse("Error: Invalid `insert_line` parameter: %d. It should be within the range of lines of the file: [0, %d]", after, len(lines))
	}
	lines = slices.Insert(lines, after, strings.Split(strings.TrimSuffix(text, "\n"), "\n")...)
	return newEdit(Insert, fmt.Sprintf("The file %s has been edited.", path), change{from: path, to: path, was: content, now: strings.Join(lines, "\n") + end}, text)
}

func (files folder) delete(path string) (*Edit, error) {
	if err := notRoot(path, "delete"); err != nil {
		return nil, err
	}
	gone := files.under(path)
	if files.has(path) {
		gone = []string{path}
	}
	if len(gone) == 0 {
		return nil, refuse("Error: The path %s does not exist", path)
	}
	e := &Edit{Command: Delete, answer: "Successfully deleted " + path}
	for _, p := range gone {
		e.changes = append(e.changes, change{from: p, was: files[p]})
		e.Takes += p + "\n" + files[p] + "\n"
	}
	return e, nil
}

func linesOf(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

func numbered(lines []string, first int) string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = fmt.Sprintf("%6d\t%s", first+i, l)
	}
	return strings.Join(out, "\n")
}

func numberedView(content string, asked []int) (string, error) {
	lines := linesOf(content)
	first, last := 1, len(lines)
	if asked != nil {
		wrong := func(why string, a ...any) (string, error) {
			shown := strings.ReplaceAll(strings.Trim(fmt.Sprint(asked), "[]"), " ", ", ")
			return "", refuse("Error: Invalid `view_range` parameter: [%s]. %s", shown, fmt.Sprintf(why, a...))
		}
		if len(asked) != 2 {
			return wrong("It should be a list of two integers.")
		}
		if first = asked[0]; first < 1 || first > max(len(lines), 1) {
			return wrong("Its first element should be within the range of lines of the file: [1, %d]", len(lines))
		}
		if asked[1] != -1 && asked[1] < first {
			return wrong("Its second element should be -1 or not smaller than the first")
		}
		if asked[1] != -1 {
			last = min(last, asked[1])
		}
	}
	size := 0
	for n := first; n <= last; n++ {
		line := numbered(lines[n-1:n], n)
		if size += utf8.RuneCountInString(line) + 1; size <= maxView+1 {
			continue
		}
		if n == first {
			return string([]rune(line)[:maxView]) + fmt.Sprintf("\n[Line %d alone is longer than one view: only its start is shown.]", n), nil
		}
		return numbered(lines[first-1:n-1], first) + fmt.Sprintf("\n[Cut after line %d of %d: view_range [%d, -1] shows the rest.]", n-1, len(lines), n), nil
	}
	return numbered(lines[min(first-1, len(lines)):last], first), nil
}

func humanSize(bytes int) string {
	size := float64(bytes)
	for _, unit := range []string{"", "K", "M"} {
		if size < 1024 || unit == "M" {
			if unit == "" || size >= 10 {
				return fmt.Sprintf("%d%s", int(math.Round(size)), unit)
			}
			return fmt.Sprintf("%.1f%s", size, unit)
		}
		size /= 1024
	}
	return ""
}

func (files folder) listing(dir string) string {
	sizes := map[string]int{dir: 0}
	if dir == Root {
		sizes[SharedRoot] = 0
	}
	for _, path := range files.under(dir) {
		at := dir
		sizes[at] += len(files[path])
		for i, part := range strings.Split(strings.TrimPrefix(path, dir+"/"), "/") {
			if i == listedLevels || strings.HasPrefix(part, ".") {
				break
			}
			at += "/" + part
			sizes[at] += len(files[path])
		}
	}
	paths := make([]string, 0, len(sizes))
	for path := range sizes {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	var b strings.Builder
	fmt.Fprintf(&b, "Here're the files and directories up to 2 levels deep in %s, excluding hidden items and node_modules:", dir)
	for _, path := range paths {
		fmt.Fprintf(&b, "\n%s\t%s", humanSize(sizes[path]), path)
	}
	return b.String()
}
