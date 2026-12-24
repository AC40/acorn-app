package routines

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"

	"acorn/internal/appsources"
	"acorn/internal/domain"
	"acorn/internal/outside"
)

// WatchEnv runs the checks that need a bot's world (implemented by the app).
type WatchEnv interface {
	// RunCommand runs a shell command in the bot's sandbox, in its home
	// folder, and returns its standard output. A non-zero exit is an error.
	RunCommand(ctx context.Context, botID, command string) (string, error)
	// BotHome is the bot's home folder.
	BotHome(ctx context.Context, botID string) (string, error)
	// CallTool calls a tool of one of the bot's connections through the
	// gateway (with its approvals) and returns the result as text.
	CallTool(ctx context.Context, botID, connectionID, tool string, args json.RawMessage) (string, error)
}

// Watch limits.
const (
	// MaxWatchFailures in a row pause a watch.
	MaxWatchFailures = 5
	// maxWatchText is the most text a check keeps.
	maxWatchText = 256 << 10
	// maxFetch is the most a page fetch reads.
	maxFetch = 4 << 20
	// maxDiff is the longest change text a run gets.
	maxDiff         = 6000
	checkTimeout    = 2 * time.Minute
	mcpCheckTimeout = 35 * time.Minute // a tool call may wait for an approval
)

// startCheck starts a check of a due watch unless one is running. The next
// check is set right away so the scheduler does not start it twice.
// Callers hold trigMu.
func (s *Service) startCheck(ctx context.Context, r domain.Routine, t domain.Trigger) bool {
	s.inMu.Lock()
	if s.inflight[t.ID] {
		s.inMu.Unlock()
		return false
	}
	s.inflight[t.ID] = true
	s.inMu.Unlock()
	now := s.now()
	next := now.Add(checkEvery(t))
	t.State.NextRunAt = &next
	_ = s.store.UpdateTriggerState(ctx, t.ID, t.Paused, t.State, now)
	go func() {
		defer func() {
			s.inMu.Lock()
			delete(s.inflight, t.ID)
			s.inMu.Unlock()
		}()
		s.checkTrigger(ctx, r, t)
	}()
	return true
}

func checkEvery(t domain.Trigger) time.Duration {
	if t.Event != nil {
		return appsources.Every(*t.Event)
	}
	return watchEvery(*t.Watch)
}

func (s *Service) checkTrigger(ctx context.Context, r domain.Routine, t domain.Trigger) {
	if t.Event != nil {
		s.checkEvents(ctx, r, t)
		return
	}
	s.check(ctx, r, t)
}

// CheckNow runs one check of a watch or event trigger and waits for it (tests and
// "Check now").
func (s *Service) CheckNow(ctx context.Context, routineID, triggerID string) error {
	s.trigMu.Lock()
	r, err := s.store.Routine(ctx, routineID)
	if err != nil {
		s.trigMu.Unlock()
		return err
	}
	t, err := s.store.RoutineTrigger(ctx, triggerID)
	s.trigMu.Unlock()
	if err != nil || t.RoutineID != routineID || t.Watch == nil && t.Event == nil {
		return fmt.Errorf("%w: this trigger checks nothing", ErrInvalid)
	}
	s.inMu.Lock()
	if s.inflight[t.ID] {
		s.inMu.Unlock()
		return nil
	}
	s.inflight[t.ID] = true
	s.inMu.Unlock()
	defer func() {
		s.inMu.Lock()
		delete(s.inflight, t.ID)
		s.inMu.Unlock()
	}()
	s.checkTrigger(ctx, r, t)
	return nil
}

// check reads the source, compares it with the baseline and starts a run
// when it changed. The first check only stores the baseline.
func (s *Service) check(ctx context.Context, r domain.Routine, t domain.Trigger) {
	w := *t.Watch
	timeout := checkTimeout
	if w.Source.Kind == domain.WatchMCP {
		timeout = mcpCheckTimeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	text, readErr := s.readSource(cctx, r.BotID, w.Source)
	cancel()
	if ctx.Err() != nil {
		return
	}

	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	// The trigger may have changed or gone while the check ran.
	cur, err := s.store.RoutineTrigger(ctx, t.ID)
	if err != nil || cur.Watch == nil || sourceKey(cur.Watch) != sourceKey(&w) {
		return
	}
	r, err = s.store.Routine(ctx, r.ID)
	if err != nil {
		return
	}
	now := s.now()
	st := cur.State
	st.LastCheckAt = &now
	if st.NextRunAt == nil {
		next := now.Add(watchEvery(*cur.Watch))
		st.NextRunAt = &next
	}
	label := s.sourceLabel(ctx, w.Source)
	if readErr != nil {
		msg := domain.Truncate(strings.TrimSpace(readErr.Error()), 400)
		st.LastError = &msg
		st.Failures++
		paused := cur.Paused
		if st.Failures >= MaxWatchFailures && !paused {
			paused = true
			reason := fmt.Sprintf("Paused after %d failed checks in a row. Last error: %s", st.Failures, msg)
			st.PausedReason = &reason
			if s.notify != nil {
				_, _ = s.notify.Notify(ctx, r.BotID, r.Name+": watch paused", reason, nil)
			}
		}
		_ = s.store.UpdateTriggerState(ctx, cur.ID, paused, st, now)
		s.publish(ctx, r.ID)
		return
	}
	st.LastError = nil
	st.Failures = 0
	if !st.HasBaseline {
		st.HasBaseline = true
		_ = s.store.SetTriggerBaseline(ctx, cur.ID, text)
		_ = s.store.UpdateTriggerState(ctx, cur.ID, cur.Paused, st, now)
		s.publish(ctx, r.ID)
		return
	}
	old, _ := s.store.TriggerBaseline(ctx, cur.ID)
	if old == text {
		_ = s.store.UpdateTriggerState(ctx, cur.ID, cur.Paused, st, now)
		if w.PostNoChanges {
			if enq := s.enqueuer(); enq != nil {
				_ = enq.PostRoutineNote(ctx, r.BotID, "watch_no_change", fmt.Sprintf("%s: no changes in %s.", r.Name, label))
			}
		}
		s.publish(ctx, r.ID)
		return
	}
	diff, added, removed := lineDiff(old, text, maxDiff)
	st.LastChangeAt = &now
	_ = s.store.SetTriggerBaseline(ctx, cur.ID, text)
	_ = s.store.UpdateTriggerState(ctx, cur.ID, cur.Paused, st, now)
	cur.State = st
	detail := changeDetail(added, removed)
	ctxText := "What changed in " + label + " since the last check (lines with - are gone, lines with + are new):\n" +
		outside.Wrap(ctx, outside.Source{Kind: "watch", Label: label}, diff)
	run := domain.RoutineRun{Trigger: domain.TriggerWatch, Detail: &detail, Context: ctxText}
	if !r.Enabled || cur.Paused {
		return
	}
	if _, err := s.fire(ctx, r, &cur, run); err != nil {
		s.log.Error("routines: fire watch", "routine", r.ID, "err", err)
	}
}

func changeDetail(added, removed int) string {
	lines := func(n int) string {
		if n == 1 {
			return "1 line"
		}
		return fmt.Sprintf("%d lines", n)
	}
	switch {
	case added > 0 && removed > 0:
		return lines(added) + " added, " + lines(removed) + " removed"
	case added > 0:
		return lines(added) + " added"
	case removed > 0:
		return lines(removed) + " removed"
	}
	return "Changed"
}

// readSource reads what a watch looks at, as text.
func (s *Service) readSource(ctx context.Context, botID string, src domain.WatchSource) (string, error) {
	var text string
	var err error
	switch src.Kind {
	case domain.WatchURL:
		text, err = s.fetchText(ctx, src.URL, src.Selector)
	case domain.WatchCommand:
		env := s.watchEnv()
		if env == nil {
			return "", errors.New("this server cannot run commands for watches")
		}
		text, err = env.RunCommand(ctx, botID, src.Command)
	case domain.WatchFile:
		env := s.watchEnv()
		if env == nil {
			return "", errors.New("this server cannot read bot files for watches")
		}
		var home string
		if home, err = env.BotHome(ctx, botID); err == nil {
			text, err = readHomePath(home, src.Path)
		}
	case domain.WatchMCP:
		env := s.watchEnv()
		if env == nil {
			return "", errors.New("this server cannot call connection tools for watches")
		}
		text, err = env.CallTool(ctx, botID, src.ConnectionID, src.Tool, src.Arguments)
		if err == nil {
			text = prettyJSON(text)
		}
	default:
		return "", fmt.Errorf("unknown source kind %q", src.Kind)
	}
	if err != nil {
		return "", err
	}
	text = normalizeText(text)
	if src.Contains != "" {
		text = keepLines(text, src.Contains)
	}
	if len(text) > maxWatchText {
		text = cutUTF8(text, maxWatchText)
	}
	return text, nil
}

// fetchText gets a page as text: HTML is turned into its visible text
// (only the part the selector picks, when set); JSON is pretty-printed.
func (s *Service) fetchText(ctx context.Context, rawURL, selector string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Acorn-Watch/1.0")
	req.Header.Set("Accept", "text/html,application/json,text/plain;q=0.9,*/*;q=0.5")
	resp, err := s.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("could not load the page: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("the page answered %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFetch))
	if err != nil {
		return "", fmt.Errorf("could not read the page: %v", err)
	}
	ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	isHTML := ct == "text/html" || ct == "application/xhtml+xml" ||
		(ct == "" && bytes.Contains(bytes.ToLower(body[:min(len(body), 512)]), []byte("<html")))
	if isHTML {
		return htmlText(body, selector)
	}
	if selector != "" {
		return "", fmt.Errorf("the page is not HTML (%s), so the CSS selector cannot be used", ct)
	}
	if !utf8.Valid(body) {
		sum := sha256.Sum256(body)
		return fmt.Sprintf("(binary content, %s, sha256 %s)", sizeText(len(body)), hex.EncodeToString(sum[:8])), nil
	}
	return prettyJSON(string(body)), nil
}

func prettyJSON(s string) string {
	b := bytes.TrimSpace([]byte(s))
	if !json.Valid(b) {
		return s
	}
	var out bytes.Buffer
	if json.Indent(&out, b, "", "  ") != nil {
		return s
	}
	return out.String()
}

var skipTags = map[string]bool{"script": true, "style": true, "noscript": true, "template": true, "svg": true, "head": true, "iframe": true}

var blockTags = map[string]bool{"p": true, "div": true, "li": true, "ul": true, "ol": true, "br": true, "tr": true, "table": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "section": true, "article": true, "header": true,
	"footer": true, "nav": true, "main": true, "aside": true, "pre": true, "blockquote": true, "dt": true, "dd": true, "dl": true,
	"hr": true, "form": true, "fieldset": true, "figure": true, "figcaption": true, "td": true, "th": true, "body": true, "title": true}

// htmlText returns the visible text of a page, or of the elements a CSS
// selector picks.
func htmlText(body []byte, selector string) (string, error) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("could not read the page: %v", err)
	}
	if selector == "" {
		return nodeText(doc), nil
	}
	sel, err := cascadia.ParseGroup(selector)
	if err != nil {
		return "", fmt.Errorf("the CSS selector %q is not valid: %v", selector, err)
	}
	nodes := cascadia.QueryAll(doc, sel)
	if len(nodes) == 0 {
		return "", fmt.Errorf("the CSS selector %q matched nothing on the page", selector)
	}
	parts := make([]string, 0, len(nodes))
	for _, n := range nodes {
		parts = append(parts, nodeText(n))
	}
	return strings.Join(parts, "\n"), nil
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			// Whitespace only marks a gap between words; lines are
			// tidied below.
			b.WriteString(" " + strings.Join(strings.Fields(n.Data), " ") + " ")
			return
		case html.ElementNode:
			if skipTags[n.Data] {
				return
			}
		}
		block := n.Type == html.ElementNode && blockTags[n.Data]
		if block {
			b.WriteString("\n")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if block {
			b.WriteString("\n")
		}
	}
	walk(n)
	lines := strings.Split(b.String(), "\n")
	for i, l := range lines {
		lines[i] = strings.Join(strings.Fields(l), " ")
	}
	return strings.Join(lines, "\n")
}

// normalizeText trims lines and drops empty ones, so that layout noise is
// not a change.
func normalizeText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	out := lines[:0]
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

func keepLines(s, contains string) string {
	needle := strings.ToLower(contains)
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(strings.ToLower(l), needle) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// readHomePath reads a file, or lists a folder, inside home. Symlinks
// that lead out of home are refused.
func readHomePath(home, rel string) (string, error) {
	homeReal, err := filepath.EvalSymlinks(home)
	if err != nil {
		return "", fmt.Errorf("the bot's home folder is missing")
	}
	p := filepath.Join(homeReal, filepath.FromSlash(rel))
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("%s does not exist", rel)
		}
		return "", err
	}
	if real != homeReal && !strings.HasPrefix(real, homeReal+string(filepath.Separator)) {
		return "", fmt.Errorf("%s leads outside the bot's home folder", rel)
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return fileText(real, info)
	}
	// A folder: one line per entry (path, size, time), up to 3 levels.
	var lines []string
	_ = filepath.WalkDir(real, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == real {
			return nil
		}
		r, _ := filepath.Rel(real, path)
		if strings.Count(r, string(filepath.Separator)) >= 3 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if len(lines) >= 2000 {
			return filepath.SkipAll
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		if d.IsDir() {
			lines = append(lines, filepath.ToSlash(r)+"/")
		} else {
			lines = append(lines, fmt.Sprintf("%s  %s  %s", filepath.ToSlash(r), sizeText(int(fi.Size())), fi.ModTime().UTC().Format("2006-01-02 15:04")))
		}
		return nil
	})
	sort.Strings(lines)
	if len(lines) == 0 {
		return "(empty folder)", nil
	}
	return strings.Join(lines, "\n"), nil
}

func fileText(p string, info fs.FileInfo) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxWatchText+1))
	if err != nil {
		return "", err
	}
	if !utf8.Valid(b) {
		h := sha256.New()
		if _, err := f.Seek(0, io.SeekStart); err == nil {
			_, _ = io.Copy(h, f)
		}
		return fmt.Sprintf("(binary file, %s, sha256 %s)", sizeText(int(info.Size())), hex.EncodeToString(h.Sum(nil)[:8])), nil
	}
	return string(b), nil
}

// lineDiff is a short line diff of two texts: "- " for lines that are gone,
// "+ " for new ones, "@@ line N" before each block. It is cut at max bytes.
func lineDiff(oldText, newText string, max int) (string, int, int) {
	a := splitLines(oldText)
	b := splitLines(newText)
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	am, bm := a[pre:len(a)-suf], b[pre:len(b)-suf]
	type op struct {
		kind byte // ' ', '-', '+'
		text string
		line int // line in the new text
	}
	var ops []op
	if len(am)*len(bm) <= 4_000_000 {
		// Longest common subsequence.
		n, m := len(am), len(bm)
		dp := make([][]int32, n+1)
		for i := range dp {
			dp[i] = make([]int32, m+1)
		}
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				if am[i] == bm[j] {
					dp[i][j] = dp[i+1][j+1] + 1
				} else if dp[i+1][j] >= dp[i][j+1] {
					dp[i][j] = dp[i+1][j]
				} else {
					dp[i][j] = dp[i][j+1]
				}
			}
		}
		i, j := 0, 0
		for i < n || j < m {
			switch {
			case i < n && j < m && am[i] == bm[j]:
				ops = append(ops, op{' ', am[i], pre + j + 1})
				i++
				j++
			case j < m && (i == n || dp[i][j+1] >= dp[i+1][j]):
				ops = append(ops, op{'+', bm[j], pre + j + 1})
				j++
			default:
				ops = append(ops, op{'-', am[i], pre + j + 1})
				i++
			}
		}
	} else {
		for _, l := range am {
			ops = append(ops, op{'-', l, pre + 1})
		}
		for j, l := range bm {
			ops = append(ops, op{'+', l, pre + j + 1})
		}
	}
	var out strings.Builder
	added, removed, hidden := 0, 0, 0
	inBlock := false
	for _, o := range ops {
		switch o.kind {
		case ' ':
			inBlock = false
			continue
		case '+':
			added++
		case '-':
			removed++
		}
		if out.Len() > max {
			hidden++
			continue
		}
		if !inBlock {
			fmt.Fprintf(&out, "@@ line %d\n", o.line)
			inBlock = true
		}
		out.WriteByte(o.kind)
		out.WriteByte(' ')
		out.WriteString(domain.Truncate(o.text, 500))
		out.WriteByte('\n')
	}
	if hidden > 0 {
		fmt.Fprintf(&out, "(… %d more changed lines not shown)\n", hidden)
	}
	return strings.TrimRight(out.String(), "\n"), added, removed
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}
