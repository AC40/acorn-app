package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"acorn/internal/domain"
	"acorn/internal/release"
	"acorn/internal/runtime"
)

// Updates without being asked, when the user wants them. The server decides
// when: a day after it first saw a version, at night, while nothing works. A
// nightly version does not wait a day: who wants those wants them early. A
// server that may replace its program then does it like any other update. One
// that was installed for the whole machine may not, so there a timer of root
// runs "acorn update --nightly", which waits for the word of the server.

const (
	// autoKey: "1" or "0"; empty when nobody has chosen.
	autoKey = "update:auto"
	// seenKey keeps the newest version and since when it is known.
	seenKey = "update:seen"

	autoWait  = 24 * time.Hour // time to take back a release that is bad
	autoTries = 2
	// A computer that sleeps at night gets its update by day after this time
	// more, when nothing has worked for a while.
	autoLate = 3 * 24 * time.Hour
	// The same for a nightly version, before the next one comes.
	nightlyLate = 12 * time.Hour
	lookEvery   = 6 * time.Hour
	lookAgain   = time.Hour // after a look that failed

	quietTicks     = 2  // between two steps of a bot nothing works for a moment
	quietTicksLate = 45 // a quarter of an hour
)

// night is when updates happen. The timer of the installer starts in it.
func night(t time.Time) bool { h := t.Local().Hour(); return h == 4 || h == 5 }

type seen struct {
	Version string    `json:"version"`
	Since   time.Time `json:"since"`
	Tries   int       `json:"tries,omitempty"`
}

func (s *Service) seen(ctx context.Context) (out seen) {
	v, _ := s.Store.Setting(ctx, seenKey)
	_ = json.Unmarshal([]byte(v), &out)
	return out
}

func (s *Service) keepSeen(ctx context.Context, v seen) {
	b, _ := json.Marshal(v)
	if err := s.Store.SetSetting(ctx, seenKey, string(b)); err != nil {
		s.Log.Error("update: remember the newest version", "err", err)
	}
}

// tried counts an update without being asked. The next one waits a day again.
func (s *Service) tried(ctx context.Context) {
	v := s.seen(ctx)
	v.Tries, v.Since = v.Tries+1, s.now()
	s.keepSeen(ctx, v)
}

// Auto says whether new versions are installed without being asked.
func (s *Service) Auto(ctx context.Context) bool {
	v, _ := s.Store.Setting(ctx, autoKey)
	return v == "1" || v == "" && s.Way().AutoBefore
}

// SetAuto turns updates without being asked on or off.
func (s *Service) SetAuto(ctx context.Context, on bool) error {
	if w := s.Way(); on && !w.CanAuto {
		return problem("not_possible", "This server cannot update itself.", w.Reason)
	}
	return KeepAuto(ctx, s.Store, on)
}

// KeepAuto writes the choice; "acorn update --auto" does so beside the server.
func KeepAuto(ctx context.Context, st interface {
	SetSetting(ctx context.Context, key, value string) error
}, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	return st.SetSetting(ctx, autoKey, v)
}

// quietFor is how many looks in a row must find no work before the server
// updates without being asked; 0: not now.
func (s *Service) quietFor(ctx context.Context) int {
	w := s.Way()
	if !w.Can && !w.Nightly || !s.Auto(ctx) {
		return 0
	}
	now := s.now()
	if now.After(s.nextLook) {
		s.nextLook = now.Add(lookEvery)
		if err := s.Check(ctx); err != nil {
			s.nextLook = now.Add(lookAgain)
		}
	}
	v := s.seen(ctx)
	due, late := v.Since.Add(autoWait), autoLate
	if release.IsNightly(v.Version) {
		late = nightlyLate
		if v.Tries == 0 {
			due = v.Since
		}
	}
	switch {
	case !release.Newer(v.Version, s.Version) || v.Tries >= autoTries || now.Before(due):
		return 0
	case night(now):
		return quietTicks
	case w.Can && now.After(due.Add(late)):
		return quietTicksLate
	}
	return 0
}

// startAuto starts an update nobody asked for.
func (s *Service) startAuto(ctx context.Context) {
	err := s.Start(ctx, true)
	var p *runtime.Problem
	if errors.As(err, &p) && (p.Code == codeUnreachable || p.Code == codeUpToDate || p.Code == codeRunning) {
		// Not the fault of the version. Not again with every look.
		s.nextTry = s.now().Add(lookAgain)
		return
	}
	s.tried(ctx)
	if err != nil {
		s.notStarted(ctx, err)
	}
}

// --- the word for the timer of root ---

// Word is what the server tells "acorn update --nightly".
type Word struct {
	Version string `json:"version"`
	// Ready: nothing works now.
	Ready bool      `json:"ready"`
	At    time.Time `json:"at"`
}

func wordPath(dataDir string) string { return filepath.Join(dataDir, "update-nightly.json") }

// tellTimer writes the word, or takes it back when there is nothing to do.
func (s *Service) tellTimer(wanted, ready bool, version string) {
	path := wordPath(s.DataDir)
	if !wanted {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			s.Log.Error("update: take back the word for the timer", "err", err)
		}
		return
	}
	b, _ := json.Marshal(Word{Version: version, Ready: ready, At: s.now()})
	err := os.WriteFile(path+".new", b, 0o600)
	if err == nil {
		err = os.Rename(path+".new", path)
	}
	if err != nil {
		s.Log.Error("update: write the word for the timer", "err", err)
	}
}

// afterTimer looks, when the server starts, at what the timer did: the word
// that said "ready" is still there when the server was replaced.
func (s *Service) afterTimer(ctx context.Context) {
	w, ok := ReadWord(s.DataDir)
	if !ok {
		return
	}
	s.tellTimer(false, false, "")
	switch {
	case !w.Ready:
	case !release.Newer(w.Version, s.Version):
		s.Tell(ctx, "Acorn was updated", "The server runs Acorn "+s.Version+" now.")
	default:
		s.tried(ctx)
		s.Tell(ctx, "The update did not work", "Acorn "+w.Version+" was not installed. The server runs "+s.Version+" as before. On the server, this says why: journalctl -u acorn-update")
	}
}

// ReadWord reads the word of the server. Root reads it in a folder that
// belongs to another user, so it follows no link and waits for no pipe.
func ReadWord(dataDir string) (w Word, ok bool) {
	fd, err := unix.Open(wordPath(dataDir), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return w, false
	}
	f := os.NewFile(uintptr(fd), "word")
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return w, false
	}
	b, err := io.ReadAll(io.LimitReader(f, 4096))
	return w, err == nil && json.Unmarshal(b, &w) == nil && w.Version != ""
}

// AwaitWord waits until the server says that nothing works, and returns the
// version to install. Without one there is nothing to do tonight.
func AwaitWord(ctx context.Context, dataDir string) (string, bool) {
	return awaitWord(ctx, dataDir, domain.Now, 10*time.Second)
}

func awaitWord(ctx context.Context, dataDir string, now func() time.Time, pause time.Duration) (string, bool) {
	begin := now()
	for {
		w, ok := ReadWord(dataDir)
		fresh := ok && now().Sub(w.At) < 2*time.Minute
		if fresh && w.Ready {
			return w.Version, true
		}
		// The server writes its word some time after the night begins.
		if since := now().Sub(begin); !fresh && since > 2*time.Minute || since > 2*time.Hour {
			return "", false
		}
		select {
		case <-ctx.Done():
			return "", false
		case <-time.After(pause):
		}
	}
}
