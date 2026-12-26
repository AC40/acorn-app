package skills

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
)

// Limits of what a skill is taken from. A repository can hold much more than
// skills, so its limit is larger than what may be installed.
const (
	MaxArchive     = 60 << 20  // an uploaded or downloaded zip
	maxRepository  = 200 << 20 // a repository as GitHub sends it (packed)
	maxUnpacked    = 1 << 30   // what is read while looking through one
	maxEntries     = 60_000
	maxFound       = 100 // skills in one source
	maxFoundTotal  = 60 << 20
	maxBranchSteps = 4
)

// Found is what a source holds.
type Found struct {
	Skills []FoundSkill
	// Problems are folders with a SKILL.md that cannot be installed.
	Problems []Problem
	Origin   *Origin // nil for a file: it cannot be looked up again
}

// FoundSkill is one skill of a source.
type FoundSkill struct {
	Bundle
	Folder string // in the source, "" = its top
	// LeftOut are links that lead out of the folder and special files.
	LeftOut []string
}

// Problem says why a folder cannot be installed.
type Problem struct {
	Folder string `json:"folder"`
	Reason string `json:"reason"`
}

// entry is one thing in an archive.
type entry struct {
	path string
	mode fs.FileMode
	link string // the target, for a link
}

// reader returns the first bytes of an entry, at most limit.
type reader func(limit int64) ([]byte, error)

// archive goes through its entries in order. A reader is only valid during
// the call.
type archive interface {
	each(context.Context, func(entry, reader) error) error
}

// maxLink is the longest target of a link that is read.
const maxLink = 4096

// --- zip ---

type zipArchive struct {
	r    *zip.Reader
	most int64 // bytes that are unpacked in one pass
}

// FromZip reads the skills in a zip.
func FromZip(ctx context.Context, data []byte) (Found, error) { return FromZipFolder(ctx, data, "") }

// FromZipFolder reads the skills at or below one folder of a zip.
func FromZipFolder(ctx context.Context, data []byte, folder string) (Found, error) {
	if len(data) > MaxArchive {
		return Found{}, invalid("the file is larger than %d MB", MaxArchive>>20)
	}
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Found{}, invalid("the file is not a zip")
	}
	return find(ctx, zipArchive{r, maxUnpacked}, folder)
}

func (z zipArchive) each(ctx context.Context, fn func(entry, reader) error) error {
	if len(z.r.File) > maxEntries {
		return errTooBig
	}
	// The sizes in the list of a zip can be a lie, and many entries can point
	// to the same packed bytes: what counts is what is unpacked.
	left := z.most
	for _, f := range z.r.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		read := func(limit int64) ([]byte, error) {
			rc, err := f.Open()
			if err != nil {
				return nil, invalid("%s in the zip cannot be read", f.Name)
			}
			defer rc.Close()
			b, err := io.ReadAll(io.LimitReader(rc, limit))
			if err != nil {
				return nil, invalid("%s in the zip is damaged", f.Name)
			}
			if left -= int64(len(b)); left < 0 {
				return nil, errTooBig
			}
			return b, nil
		}
		e := entry{path: f.Name, mode: f.Mode()}
		if e.mode&fs.ModeSymlink != 0 {
			to, err := read(maxLink)
			if err != nil {
				return err
			}
			e.link = string(to)
		}
		if err := fn(e, read); err != nil {
			return err
		}
	}
	return nil
}

// --- the tar that GitHub makes of a repository ---

type tarArchive struct {
	f      *os.File
	commit string
}

var errTooBig = invalid("there is too much in it: give the address of a smaller repository, or a zip of the skill folder")

func (t *tarArchive) each(ctx context.Context, fn func(entry, reader) error) error {
	if _, err := t.f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	gz, err := gzip.NewReader(t.f)
	if err != nil {
		return invalid("the download is damaged")
	}
	limited := &io.LimitedReader{R: gz, N: maxUnpacked}
	tr := tar.NewReader(limited)
	for n := 0; ; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if limited.N <= 0 || n > maxEntries {
			return errTooBig
		}
		if err != nil {
			return invalid("the download is damaged")
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			t.commit = h.PAXRecords["comment"] // git archive writes the commit there
			continue
		}
		// Everything lies in one folder "<repository>-<ref>".
		_, rest, ok := strings.Cut(h.Name, "/")
		if !ok || rest == "" {
			continue
		}
		e := entry{path: rest, mode: h.FileInfo().Mode()}
		if h.Typeflag == tar.TypeSymlink {
			e.link = h.Linkname
		} else if h.Typeflag == tar.TypeLink {
			e.mode |= fs.ModeIrregular
		}
		err = fn(e, func(limit int64) ([]byte, error) {
			b, err := io.ReadAll(io.LimitReader(tr, limit))
			if err != nil {
				return nil, invalid("%s cannot be read", rest)
			}
			return b, nil
		})
		if err != nil {
			return err
		}
	}
}

// --- finding skills ---

// folder is a folder with a SKILL.md.
type folder struct {
	path    string // in the source, "" = its top
	files   []File
	leftOut []string
	size    int   // of all files, with copies
	kept    int   // bytes in memory: copies share them
	err     error // why it cannot be installed
}

// rel is the place in the folder of a path of the source.
func (f *folder) rel(p string) string {
	if f.path == "" {
		return p
	}
	return strings.TrimPrefix(p, f.path+"/")
}

// add takes a file in under all its names. Over a limit the folder keeps
// nothing.
func (f *folder) add(names []string, data []byte, executable bool) {
	for _, name := range names {
		f.files = append(f.files, newFile(f.rel(name), data, executable))
		f.size += len(data)
	}
	f.kept += len(data)
	switch {
	case len(data) > MaxFileSize:
		f.err = invalid("%s is larger than %d MB", path.Base(names[0]), MaxFileSize>>20)
	case f.size > MaxTotalSize:
		f.err = invalid("the folder is larger than %d MB", MaxTotalSize>>20)
	case len(f.files) > MaxFiles:
		f.err = invalid("the folder has more than %d files", MaxFiles)
	}
	if f.err != nil {
		f.files, f.kept = nil, 0
	}
}

// folders are the skills of a source: those nearest to the top come first.
type folders struct {
	list []*folder
	at   map[string]*folder // by path
}

// of is the folder that a path belongs to, or nil.
func (in folders) of(p string) *folder {
	for p != "" {
		if p = path.Dir(p); p == "." {
			p = ""
		}
		if f := in.at[p]; f != nil {
			return f
		}
	}
	return nil
}

// find looks for folders with a SKILL.md at or below a folder.
func find(ctx context.Context, a archive, below string) (Found, error) {
	files, err := collect(ctx, a, below)
	if err != nil {
		return Found{}, err
	}
	in, err := skillFolders(files)
	if err != nil {
		return Found{}, err
	}
	copies := in.links(files)
	if err := in.read(ctx, a, files, copies); err != nil {
		return Found{}, err
	}
	return in.found()
}

// collect returns what lies at or below a folder, by its path; links too.
func collect(ctx context.Context, a archive, below string) (map[string]entry, error) {
	files := map[string]entry{}
	err := a.each(ctx, func(e entry, _ reader) error {
		if e.mode.IsDir() || junk(e.path) {
			return nil
		}
		p, ok := CleanPath(e.path)
		if !ok {
			// A file that wants out of the archive: nothing in it is to be trusted.
			if strings.Contains(e.path, "..") || strings.HasPrefix(e.path, "/") {
				return invalid("the archive holds a file that would be written outside of its folder (%q)", e.path)
			}
			return nil
		}
		if below == "" || strings.HasPrefix(p, below+"/") {
			files[p] = e
		}
		return nil
	})
	return files, err
}

// skillFolders are the folders with a SKILL.md. One inside a skill belongs to
// that skill (a template, an example).
func skillFolders(files map[string]entry) (folders, error) {
	in := folders{at: map[string]*folder{}}
	var mds []string
	for p := range files {
		if path.Base(p) == FileName {
			mds = append(mds, p)
		}
	}
	slices.SortFunc(mds, func(x, y string) int {
		return cmp.Or(strings.Count(x, "/")-strings.Count(y, "/"), strings.Compare(path.Dir(x), path.Dir(y)))
	})
	for _, p := range mds {
		if in.of(p) != nil {
			continue
		}
		f := &folder{path: strings.TrimSuffix(strings.TrimSuffix(p, FileName), "/")}
		in.at[f.path] = f
		in.list = append(in.list, f)
	}
	if len(in.list) == 0 {
		return in, invalid("there is no SKILL.md in it")
	}
	if len(in.list) > maxFound {
		return in, invalid("there are more than %d skills in it: give the address of one folder", maxFound)
	}
	return in, nil
}

// links sorts out what is no plain file. A link to a file of the same skill
// becomes a copy of that file: it returns the names of the copies by the file.
// All others are left out.
func (in folders) links(files map[string]entry) map[string][]string {
	copies := map[string][]string{}
	for p, e := range files {
		f := in.of(p)
		if f == nil || e.mode.IsRegular() {
			continue
		}
		if e.link != "" && !path.IsAbs(e.link) {
			to := path.Join(path.Dir(p), e.link)
			if t, ok := files[to]; ok && t.mode.IsRegular() && in.of(to) == f {
				copies[to] = append(copies[to], p)
				continue
			}
		}
		f.leftOut = append(f.leftOut, f.rel(p))
	}
	return copies
}

// read fills the folders with their files.
func (in folders) read(ctx context.Context, a archive, files map[string]entry, copies map[string][]string) error {
	total := 0
	return a.each(ctx, func(e entry, read reader) error {
		p, ok := CleanPath(e.path)
		if !ok || !e.mode.IsRegular() || junk(e.path) {
			return nil
		}
		if _, known := files[p]; !known {
			return nil
		}
		f := in.of(p)
		if f == nil || f.err != nil {
			return nil
		}
		b, err := read(MaxFileSize + 1)
		if err != nil {
			return err
		}
		total -= f.kept
		f.add(append([]string{p}, copies[p]...), b, e.mode&0o111 != 0)
		if total += f.kept; total > maxFoundTotal {
			return errTooBig
		}
		return nil
	})
}

// found checks the folders and says what is wrong with those that are no
// skills.
func (in folders) found() (Found, error) {
	var out Found
	at := map[string]FoundSkill{}
	for _, f := range in.list {
		b, err := Bundle{}, f.err
		if err == nil {
			b, err = NewBundle(f.files)
		}
		if err == nil {
			if first, taken := at[b.Name]; taken {
				if first.Hash() == b.Hash() {
					continue // the same skill once more, for another program
				}
				err = invalid("%q has the same name (%s)", cmp.Or(first.Folder, "the top folder"), b.Name)
			}
		}
		if err != nil {
			out.Problems = append(out.Problems, Problem{Folder: f.path, Reason: Reason(err)})
			continue
		}
		slices.Sort(f.leftOut)
		s := FoundSkill{Bundle: b, Folder: f.path, LeftOut: f.leftOut}
		at[b.Name] = s
		out.Skills = append(out.Skills, s)
	}
	if len(out.Skills) == 0 {
		return Found{}, invalid("no skill in it can be installed: %s", out.Problems[0].Reason)
	}
	slices.SortFunc(out.Skills, func(x, y FoundSkill) int { return strings.Compare(x.Name, y.Name) })
	return out, nil
}

// Reason is an error of this package without its prefix, for people.
func Reason(err error) string { return strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": ") }

// --- addresses ---

// webAddress reads an address that a person typed. It must be https.
func webAddress(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil {
		return nil, invalid("the address is not valid")
	}
	if u.Scheme != "https" {
		return nil, invalid("the address must start with https://")
	}
	return u, nil
}

// github is an address on GitHub.
type github struct {
	owner, repo string
	view        string // tree (a folder), blob or raw (a file), "" = the repository
	// rest is "<ref>/<path>": only GitHub knows how many parts belong to the
	// name of the branch.
	rest []string
}

func parseGitHub(u *url.URL) (github, bool) {
	if h := strings.ToLower(u.Hostname()); h != "github.com" && h != "www.github.com" {
		return github{}, false
	}
	p := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(p) < 2 || p[0] == "" || slices.Contains(p, "..") {
		return github{}, false
	}
	g := github{owner: p[0], repo: strings.TrimSuffix(p[1], ".git")}
	if len(p) == 2 {
		return g, true
	}
	g.view, g.rest = p[2], p[3:]
	switch g.view {
	case "tree":
		return g, len(g.rest) >= 1
	case "blob", "raw":
		return g, len(g.rest) >= 2
	}
	return github{}, false // another page
}

// folder is the folder to look for skills in; false for a file. A link to a
// SKILL.md means the folder around it.
func (g github) folder() (github, bool) {
	if g.view == "blob" && g.rest[len(g.rest)-1] == FileName {
		g.view, g.rest = "tree", g.rest[:len(g.rest)-1]
	}
	return g, g.view == "" || g.view == "tree"
}

// raw is the address of the file itself; for a folder, of its SKILL.md.
func (g github) raw() string {
	file := g.rest
	if g.view == "tree" {
		file = append(slices.Clone(file), FileName)
	}
	return (&url.URL{Scheme: "https", Host: "raw.githubusercontent.com", Path: "/" + g.owner + "/" + g.repo + "/" + strings.Join(file, "/")}).String()
}

// FromAddress reads the skills at an address: a repository or a folder on
// GitHub, a SKILL.md, or a zip.
func (l *Library) FromAddress(ctx context.Context, raw string) (Found, error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := webAddress(raw)
	if err != nil {
		return Found{}, err
	}
	link := u.String()
	if g, ok := parseGitHub(u); ok {
		if in, ok := g.folder(); ok {
			return l.fromGitHub(ctx, in)
		}
		link = g.raw()
	}
	var b bytes.Buffer
	if err := l.download(ctx, link, &b, MaxArchive); err != nil {
		return Found{}, err
	}
	var f Found
	if bytes.HasPrefix(b.Bytes(), []byte("PK\x03\x04")) {
		f, err = FromZip(ctx, b.Bytes())
	} else {
		var one Bundle
		if one, err = NewBundle([]File{newFile(FileName, b.Bytes(), false)}); err == nil {
			f.Skills = []FoundSkill{{Bundle: one}}
		}
	}
	if err != nil {
		return Found{}, err
	}
	f.Origin = &Origin{URL: u.String()}
	return f, nil
}

// Fetch downloads the text of one SKILL.md. A page of GitHub that shows a
// file or a folder stands for that file, or for the SKILL.md of that folder.
func (l *Library) Fetch(ctx context.Context, raw string) (string, error) {
	u, err := webAddress(raw)
	if err != nil {
		return "", err
	}
	link := u.String()
	if g, ok := parseGitHub(u); ok && g.view != "" {
		link = g.raw()
	}
	var b strings.Builder
	if err := l.download(ctx, link, &b, MaxSize); err != nil {
		return "", err
	}
	return b.String(), nil
}

func (l *Library) fromGitHub(ctx context.Context, g github) (Found, error) {
	tmp, err := os.CreateTemp("", "acorn-skills-*")
	if err != nil {
		return Found{}, err
	}
	defer func() { tmp.Close(); os.Remove(tmp.Name()) }()
	ref, folder := "HEAD", ""
	for n := 1; ; n++ {
		if len(g.rest) > 0 {
			ref, folder = strings.Join(g.rest[:n], "/"), strings.Join(g.rest[n:], "/")
		}
		err = l.download(ctx, "https://codeload.github.com/"+url.PathEscape(g.owner)+"/"+url.PathEscape(g.repo)+"/tar.gz/"+(&url.URL{Path: ref}).EscapedPath(), tmp, maxRepository)
		if !errors.Is(err, errMissing) || n >= len(g.rest) || n == maxBranchSteps {
			break
		}
	}
	if errors.Is(err, errMissing) {
		return Found{}, invalid("GitHub has no public repository or branch at this address")
	}
	if err != nil {
		return Found{}, err
	}
	t := &tarArchive{f: tmp}
	f, err := find(ctx, t, folder)
	if err != nil {
		return Found{}, err
	}
	at := "https://github.com/" + g.owner + "/" + g.repo
	if len(g.rest) > 0 {
		at += "/tree/" + strings.Join(g.rest, "/")
	}
	f.Origin = &Origin{URL: at, Commit: t.commit}
	return f, nil
}

var errMissing = fmt.Errorf("%w: there is nothing at this address", ErrInvalid)

// download writes what is at a link to w (an empty file or buffer).
func (l *Library) download(ctx context.Context, link string, w io.Writer, limit int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return invalid("the address is not valid")
	}
	req.Header.Set("User-Agent", "Acorn")
	resp, err := l.web.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return invalid("%s could not be reached: %s", req.URL.Hostname(), strings.TrimPrefix(err.Error(), "linkpreview: "))
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return errMissing
	case resp.StatusCode != http.StatusOK:
		return invalid("%s answered with an error (%d)", req.URL.Hostname(), resp.StatusCode)
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return invalid("the download from %s broke off", req.URL.Hostname())
	}
	if n > limit {
		if limit < 1<<20 {
			return invalid("what is at this address is larger than %d KB", limit>>10)
		}
		return invalid("what is at this address is larger than %d MB", limit>>20)
	}
	return nil
}
