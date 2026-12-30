package backup

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"acorn/internal/ownserver"
)

type Copy struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
	Own       bool      `json:"own"`
}

type offsitePlace interface {
	Put(ctx context.Context, name string, r io.Reader) error
	Get(ctx context.Context, name string) (io.ReadCloser, error)
	List(ctx context.Context) ([]Copy, error)
	Delete(ctx context.Context, name string) error
	Close() error
}

type offsiteTarget struct {
	Offsite
	secrets offsiteSecrets
	state   offsiteState
}

func (s *Service) offsiteTarget(ctx context.Context) (offsiteTarget, error) {
	s.offMu.Lock()
	defer s.offMu.Unlock()
	return s.readTargetLocked(ctx)
}

func (s *Service) offsiteNow(ctx context.Context) (Offsite, offsiteState, error) {
	s.offMu.Lock()
	defer s.offMu.Unlock()
	o, err := s.offsite(ctx)
	if err != nil {
		return o, offsiteState{}, err
	}
	st, err := s.offsiteState(ctx)
	return o, st, err
}

func (s *Service) readTargetLocked(ctx context.Context) (t offsiteTarget, err error) {
	if t.Offsite, err = s.offsite(ctx); err != nil {
		return t, err
	}
	if t.state, err = s.offsiteState(ctx); err != nil {
		return t, err
	}
	t.secrets, err = s.offsiteSecrets(ctx)
	return t, err
}

func (s *Service) openOffsite(ctx context.Context, t offsiteTarget) (offsitePlace, error) {
	if err := t.complete(t.secrets); err != nil {
		return nil, err
	}
	p, key, err := s.connect(ctx, t)
	if err != nil {
		return nil, err
	}
	if t.state.HostKey == "" && key != "" {
		err := s.setOffsiteState(ctx, t.Offsite, func(st *offsiteState) {
			if st.HostKey == "" {
				st.HostKey = key
			}
		})
		if err != nil {
			p.Close()
			return nil, err
		}
	}
	return p, nil
}

func connectOffsite(ctx context.Context, t offsiteTarget) (offsitePlace, string, error) {
	p, key, err := dialSFTP(ctx, t.Offsite, t.secrets, t.state.HostKey)
	if err != nil {
		return nil, "", err
	}
	return p, key, nil
}

func offsiteDialer() *net.Dialer {
	return &net.Dialer{Timeout: 20 * time.Second, KeepAlive: 15 * time.Second, ControlContext: func(_ context.Context, _, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		if a := ap.Addr(); ownserver.Blocked(a) {
			return &Problem{"invalid_input", "Backups cannot go to the address " + a.Unmap().String() + ".", "Enter the address of your storage."}
		}
		return nil
	}}
}

var copyName = regexp.MustCompile(`^acorn-(?:([0-9a-f]{8})-)?([0-9]{8}-[0-9]{6})\.acornbackup$`)

func nameOfCopy(id string, at time.Time) string {
	return "acorn-" + id + "-" + at.UTC().Format("20060102-150405") + FileExt
}

func parseCopy(name, id string, size int64) (Copy, bool) {
	m := copyName.FindStringSubmatch(name)
	if m == nil {
		return Copy{}, false
	}
	at, err := time.Parse("20060102-150405", m[2])
	return Copy{Name: name, Size: size, CreatedAt: at, Own: id != "" && m[1] == id}, err == nil
}

func (s *Service) Copies(ctx context.Context) (out []Copy, err error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	defer func() { err = offsiteProblem(because(ctx, err)) }()
	t, err := s.offsiteTarget(ctx)
	if err != nil {
		return nil, err
	}
	p, err := s.openOffsite(ctx, t)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	return copies(ctx, p, t.state.ID)
}

func copies(ctx context.Context, p offsitePlace, id string) ([]Copy, error) {
	all, err := p.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []Copy{}
	for _, f := range all {
		if c, ok := parseCopy(f.Name, id, f.Size); ok {
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(a, b Copy) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out, nil
}

func (s *Service) TestOffsite(ctx context.Context, in OffsitePatch) (err error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	defer func() { err = offsiteProblem(because(ctx, err)) }()
	before, err := s.offsiteTarget(ctx)
	if err != nil {
		return err
	}
	t, err := s.patched(before, in)
	if err != nil {
		return err
	}
	hostKey, err := s.tryPlace(ctx, t)
	if err != nil {
		return err
	}
	moved, err := s.keepTested(ctx, before, t, in, hostKey)
	if err != nil {
		return err
	}
	if moved {
		s.cancelCopy()
	}
	s.changed()
	return nil
}

func (s *Service) tryPlace(ctx context.Context, t offsiteTarget) (hostKey string, err error) {
	if err := t.complete(t.secrets); err != nil {
		return "", err
	}
	p, hostKey, err := s.connect(ctx, t)
	if err != nil {
		return "", err
	}
	defer p.Close()
	name, text := "acorn-"+t.state.ID+"-test.txt", "Acorn can write here. "+s.Now().Format(time.RFC3339)
	if err := p.Put(ctx, name, strings.NewReader(text)); err != nil {
		return "", err
	}
	return hostKey, errors.Join(checkTest(ctx, p, name, text), p.Delete(ctx, name))
}

func checkTest(ctx context.Context, p offsitePlace, name, text string) error {
	r, err := p.Get(ctx, name)
	if err != nil {
		return err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, 1000))
	if err != nil {
		return err
	}
	if string(b) != text {
		return &Problem{"damaged", "The test file came back different.", "Try another destination."}
	}
	_, err = p.List(ctx)
	return err
}

func because(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); err != nil && cause != nil {
		return cause
	}
	return err
}

func offsiteProblem(err error) error {
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	return problemOf(err)
}

func problemCode(err error) string { return problemOf(err).Code }

func problemOf(err error) *Problem {
	var p *Problem
	var ne net.Error
	var dns *net.DNSError
	switch {
	case errors.As(err, &p):
		return p
	case errors.As(err, &dns):
		return &Problem{"unreachable", "There is no server named " + dns.Name + ".", "Check the address."}
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout():
		return &Problem{"unreachable", "The offsite storage does not answer.", "Check that it is on, and that this server can reach it."}
	case errors.Is(err, syscall.ECONNREFUSED):
		return &Problem{"unreachable", "Nothing answers at this address and port.", "Check the address and the port."}
	case errors.Is(err, os.ErrPermission):
		return &Problem{"not_allowed", "Acorn may not write in this folder.", "Allow the user to write there, or choose another folder."}
	case errors.Is(err, os.ErrNotExist):
		return &Problem{"not_found", "The folder or the file is not there.", "Check the name of the folder."}
	}
	return &Problem{"offsite_failed", sentence(err), "Try again. When it goes on, check the offsite storage."}
}
