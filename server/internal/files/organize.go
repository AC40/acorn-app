package files

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"acorn/internal/domain"
)

var ErrBadMove = errors.New("cannot move")

type TakenError struct{ Paths []string }

func (e *TakenError) Error() string { return "already there: " + strings.Join(e.Paths, ", ") }

type OnTaken string

const (
	OnTakenReplace OnTaken = "replace"
	OnTakenKeep    OnTaken = "keep"
)

func (o OnTaken) Valid() bool { return o == "" || o == OnTakenReplace || o == OnTakenKeep }

type Move struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type spot struct {
	dir  *os.Root
	name string
	path string
}

func (s spot) stat() (fs.FileInfo, error) { return s.dir.Lstat(s.name) }

type spots struct {
	in   folders
	dirs map[string]*os.Root
}

func (r Root) spots() (*spots, error) {
	in, err := r.open()
	return &spots{in, map[string]*os.Root{}}, err
}

func (s *spots) Close() {
	for _, d := range s.dirs {
		_ = d.Close()
	}
	s.in.Close()
}

func (s *spots) find(p string) (spot, error) {
	clean := path.Clean("/" + p)
	name := path.Base(clean)
	if clean == "/" || clean == "/shared" && len(s.in) > 1 {
		return spot{}, ErrOutside
	}
	if strings.ContainsFunc(name, func(c rune) bool { return c < ' ' || c == 0x7f }) || len(name) > 255 {
		return spot{}, fmt.Errorf("%w: this name is not possible", ErrBadMove)
	}
	at, err := s.in.find(path.Dir(clean))
	if err != nil {
		return spot{}, err
	}
	full := filepath.Join(at.path(), name)
	for _, f := range s.in {
		if f.Name() == full {
			return spot{}, ErrOutside
		}
	}
	dir := s.dirs[at.path()]
	if dir == nil {
		if dir, err = at.in.OpenRoot(at.rel); errors.Is(err, syscall.ENOTDIR) {
			return spot{}, fmt.Errorf("%w: %s is not a folder", ErrBadMove, path.Dir(clean))
		} else if err != nil {
			return spot{}, err
		}
		s.dirs[at.path()] = dir
	}
	return spot{dir, name, full}, nil
}

func taken(src, dst spot) (bool, error) {
	d, err := dst.stat()
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	s, err := src.stat()
	if err != nil {
		return false, err
	}
	return !(os.SameFile(s, d) && strings.EqualFold(src.path, dst.path)), nil
}

func rename(from, to spot) error {
	a, err := from.dir.Open(".")
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := to.dir.Open(".")
	if err != nil {
		return err
	}
	defer b.Close()
	err = renameNew(int(a.Fd()), from.name, int(b.Fd()), to.name)
	unknown := errors.Is(err, unix.EINVAL) || errors.Is(err, errors.ErrUnsupported) // a disk that cannot promise it
	if unknown || errors.Is(err, fs.ErrExist) {
		other, terr := taken(from, to)
		switch {
		case terr != nil:
			return terr
		case !other:
			err = unix.Renameat(int(a.Fd()), from.name, int(b.Fd()), to.name)
		default:
			err = unix.EEXIST
		}
	}
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from.path, New: to.path, Err: err}
	}
	return nil
}

func (r Root) MoveAll(dst Root, moves []Move, onTaken OnTaken) ([]Move, error) {
	src, err := r.spots()
	if err != nil {
		return nil, err
	}
	defer src.Close()
	into, err := dst.spots()
	if err != nil {
		return nil, err
	}
	defer into.Close()
	type job struct{ from, to spot }
	jobs := make([]job, len(moves))
	names := map[string]bool{}
	var clash []string
	for i, m := range moves {
		from, err := src.find(m.From)
		if err != nil {
			return nil, err
		}
		if _, err := from.stat(); err != nil {
			return nil, err
		}
		to, err := into.find(m.To)
		if err != nil {
			return nil, err
		}
		if from.path != to.path && within(to.path, from.path) {
			return nil, fmt.Errorf("%w: a folder cannot go into itself", ErrBadMove)
		}
		if from.path != to.path && within(from.path, to.path) {
			return nil, fmt.Errorf("%w: a folder cannot be replaced by something in it", ErrBadMove)
		}
		other := false
		if from.path != to.path {
			if other, err = taken(from, to); err != nil {
				return nil, err
			}
		}
		if names[to.path] || other {
			clash = append(clash, path.Clean("/"+m.To))
		}
		names[to.path] = true
		jobs[i] = job{from, to}
	}
	if len(clash) > 0 && onTaken == "" {
		return nil, &TakenError{clash}
	}
	done := make([]Move, 0, len(moves))
	placed := map[string]bool{}
	var steps moveSteps
	defer steps.clean()
	for i, j := range jobs {
		m := Move{From: path.Clean("/" + moves[i].From), To: path.Clean("/" + moves[i].To)}
		if j.from.path == j.to.path {
			continue
		}
		to, err := steps.place(j.from, j.to, onTaken, placed)
		if errors.Is(err, fs.ErrExist) {
			err = &TakenError{[]string{m.To}}
		}
		if errors.Is(err, syscall.EXDEV) {
			err = fmt.Errorf("%w: the folders are on different disks", ErrBadMove)
		}
		if err != nil {
			return nil, errors.Join(err, steps.back())
		}
		m.To = path.Join(path.Dir(m.To), to.name)
		placed[to.path] = true
		done = append(done, m)
	}
	return done, nil
}

type moveSteps struct {
	renames []struct{ from, to spot }
	asides  []aside
}

type aside struct {
	at  spot
	dir *os.Root
}

func (s *moveSteps) rename(from, to spot) error {
	if err := rename(from, to); err != nil {
		return err
	}
	s.renames = append(s.renames, struct{ from, to spot }{from, to})
	return nil
}

const maxTries = 10

func (s *moveSteps) place(from, to spot, onTaken OnTaken, placed map[string]bool) (spot, error) {
	for try := 1; ; try++ {
		at := to
		other, err := taken(from, to)
		if err != nil {
			return at, err
		}
		replace := other && onTaken == OnTakenReplace && !placed[to.path]
		if other && !replace {
			if onTaken == "" {
				return at, fs.ErrExist
			}
			if at, err = free(to); err != nil {
				return at, err
			}
		}
		if err = s.move(from, at, replace); !errors.Is(err, fs.ErrExist) || try == maxTries {
			return at, err
		}
	}
}

func (s *moveSteps) move(from, to spot, replace bool) error {
	if replace {
		at := spot{dir: to.dir, name: ".acorn-replaced-" + domain.NewID()}
		if err := at.dir.Mkdir(at.name, 0o700); err != nil {
			return err
		}
		dir, err := at.dir.OpenRoot(at.name)
		if err != nil {
			return errors.Join(err, at.dir.Remove(at.name))
		}
		s.asides = append(s.asides, aside{at, dir})
		if err := s.rename(to, spot{dir: dir, name: "old"}); err != nil {
			return err
		}
	}
	return s.rename(from, to)
}

func (s *moveSteps) back() error {
	for _, r := range slices.Backward(s.renames) {
		if err := rename(r.to, r.from); err != nil {
			s.asides = nil
			return err
		}
	}
	return nil
}

func (s *moveSteps) clean() {
	for _, a := range s.asides {
		_ = a.dir.Close()
		_ = RemoveTreeIn(a.at.dir, a.at.name)
	}
}

func free(s spot) (spot, error) {
	ext := path.Ext(s.name)
	if fi, err := s.stat(); err == nil && fi.IsDir() {
		ext = ""
	}
	var to spot
	var err error
	numbered(s.name, ext, func(name string) bool {
		to = spot{s.dir, name, filepath.Join(filepath.Dir(s.path), name)}
		_, err = to.stat()
		return err == nil
	})
	if !errors.Is(err, fs.ErrNotExist) {
		return spot{}, err
	}
	return to, nil
}

func FreeName(name string, taken func(string) bool) string {
	if !taken(name) {
		return name
	}
	return numbered(name, path.Ext(name), taken)
}

func numbered(name, ext string, taken func(string) bool) string {
	if ext == name {
		ext = ""
	}
	stem := strings.TrimSuffix(name, ext)
	for n := 2; ; n++ {
		if name = fmt.Sprintf("%s %d%s", stem, n, ext); !taken(name) {
			return name
		}
	}
}

func (r Root) NewFolder(p string) (domain.FileEntry, error) {
	in, err := r.spots()
	if err != nil {
		return domain.FileEntry{}, err
	}
	defer in.Close()
	at, err := in.find(p)
	if err != nil {
		return domain.FileEntry{}, err
	}
	clean := path.Clean("/" + p)
	if err := at.dir.Mkdir(at.name, 0o755); errors.Is(err, fs.ErrExist) {
		return domain.FileEntry{}, &TakenError{[]string{clean}}
	} else if err != nil {
		return domain.FileEntry{}, err
	}
	fi, err := at.stat()
	if err != nil {
		return domain.FileEntry{}, err
	}
	return entry(clean, fi), nil
}
