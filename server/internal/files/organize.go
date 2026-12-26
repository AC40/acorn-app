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

// ErrBadMove is a move or a name that can never work.
var ErrBadMove = errors.New("cannot move")

// TakenError says that something already has the name.
type TakenError struct{ Paths []string }

func (e *TakenError) Error() string { return "already there: " + strings.Join(e.Paths, ", ") }

// OnTaken is what MoveAll does when something already has the name.
type OnTaken string

// The zero value moves nothing and tells what is there.
const (
	OnTakenReplace OnTaken = "replace"
	OnTakenKeep    OnTaken = "keep" // both: the new one gets a number
)

// Valid says whether o is one of them.
func (o OnTaken) Valid() bool { return o == "" || o == OnTakenReplace || o == OnTakenKeep }

// Move is one file or folder that gets another path.
type Move struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// spot is an entry itself, also when it is a link: the open folder it is in,
// and its name there. Nobody can put a link into the way to it any more.
type spot struct {
	dir  *os.Root
	name string
	path string // for comparing
}

func (s spot) stat() (fs.FileInfo, error) { return s.dir.Lstat(s.name) }

// spots finds entries of a Root and keeps the folders they are in open.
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

// find returns the spot of a path; the folder it is in must be there. The
// root, the shared link and the shared folder are none: they stay where they
// are.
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

// taken reports whether another entry than src is at dst. A disk that does
// not tell "a" from "A" has the same entry at both.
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

// rename moves an entry between two open folders, which os.Root cannot do.
// It never replaces anything: a bot can put a file there at any moment. Then
// the error is fs.ErrExist.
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
		case !other: // free, or the same entry with other upper and lower case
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

// MoveAll moves files and folders of r to paths in dst (r itself for a
// rename). When something has one of the names and onTaken is empty, nothing
// moves and the error is a *TakenError. All moves are done or none. It
// returns them as they were done: with OnTakenKeep a name can get a number.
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
	placed := map[string]bool{} // what this call put there is never replaced
	var steps moveSteps
	defer steps.clean()
	for i, j := range jobs {
		m := Move{From: path.Clean("/" + moves[i].From), To: path.Clean("/" + moves[i].To)}
		if j.from.path == j.to.path {
			continue
		}
		to, err := steps.place(j.from, j.to, onTaken, placed)
		if errors.Is(err, fs.ErrExist) { // it came after the check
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

// moveSteps are the renames of one MoveAll. What is replaced is set aside
// until all is done, so that a move that fails half way loses nothing.
type moveSteps struct {
	renames []struct{ from, to spot }
	asides  []aside
}

// aside is a new folder beside what is replaced.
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

// maxTries is how often a move starts again because something new has its name.
const maxTries = 10

// place moves an entry to a spot, or beside it, and returns where it is. The
// error is fs.ErrExist when something has the name and nobody said what to do.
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

// back undoes the renames, the last one first.
func (s *moveSteps) back() error {
	for _, r := range slices.Backward(s.renames) {
		if err := rename(r.to, r.from); err != nil {
			s.asides = nil // what was set aside stays, rather than being lost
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

// free returns the first free spot beside s.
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

// FreeName returns name, or the first one with a number that is not taken.
func FreeName(name string, taken func(string) bool) string {
	if !taken(name) {
		return name
	}
	return numbered(name, path.Ext(name), taken)
}

// numbered counts as Finder does: "a 2.txt".
func numbered(name, ext string, taken func(string) bool) string {
	if ext == name { // ".profile"
		ext = ""
	}
	stem := strings.TrimSuffix(name, ext)
	for n := 2; ; n++ {
		if name = fmt.Sprintf("%s %d%s", stem, n, ext); !taken(name) {
			return name
		}
	}
}

// NewFolder makes a folder; the folder it goes into must be there. When the
// name is taken, the error is a *TakenError.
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
