package backup

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type sftpPlace struct {
	conn   *ssh.Client
	c      *sftp.Client
	folder string
}

// newSSHKey makes the key Acorn signs in with.
func newSSHKey() (string, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	block, err := ssh.MarshalPrivateKey(key, "acorn-backups")
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(block)), nil
}

// publicLine is the line for authorized_keys ("" without a key).
func publicLine(key string) string {
	if key == "" {
		return ""
	}
	s, err := ssh.ParsePrivateKey([]byte(key))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey()))) + " acorn-backups"
}

func fingerprint(line string) string {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(k)
}

// dialSFTP signs in. known is the key the server showed the first time, or "".
// It returns the key the server has now.
func dialSFTP(ctx context.Context, o Offsite, sec offsiteSecrets, known string) (*sftpPlace, string, error) {
	var seen ssh.PublicKey
	conf := &ssh.ClientConfig{User: o.User, HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
		seen = k
		if known != "" && fingerprint(known) != ssh.FingerprintSHA256(k) {
			return &Problem{"host_key_changed", "The server at " + o.Host + " shows another key than before (" + ssh.FingerprintSHA256(k) + ").",
				"When you set the server up again, trust the new key. If you did not, somebody may be between you and it."}
		}
		return nil
	}}
	if kind, _, ok := strings.Cut(known, " "); ok {
		// Ask for the kind of key that is known: a server has several.
		conf.HostKeyAlgorithms = []string{kind}
		if kind == ssh.KeyAlgoRSA {
			conf.HostKeyAlgorithms = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
		}
	}
	if o.SignIn == SignInKey {
		s, err := ssh.ParsePrivateKey([]byte(sec.Key))
		if err != nil {
			return nil, "", err
		}
		conf.Auth = []ssh.AuthMethod{ssh.PublicKeys(s)}
	} else {
		conf.Auth = []ssh.AuthMethod{ssh.Password(sec.Login),
			// Some storage boxes ask for the password as a question.
			ssh.KeyboardInteractive(func(_, _ string, qs []string, _ []bool) ([]string, error) {
				out := make([]string, len(qs))
				for i := range qs {
					out[i] = sec.Login
				}
				return out, nil
			})}
	}
	addr := net.JoinHostPort(o.Host, strconv.Itoa(o.Port))
	raw, err := offsiteDialer().DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, "", err
	}
	stop := context.AfterFunc(ctx, func() { raw.Close() }) // for the whole time: ends what hangs
	_ = raw.SetDeadline(time.Now().Add(30 * time.Second))
	conn, chans, reqs, err := ssh.NewClientConn(raw, addr, conf)
	if err != nil {
		stop()
		raw.Close()
		return nil, "", signInProblem(err)
	}
	_ = raw.SetDeadline(time.Time{})
	client := ssh.NewClient(conn, chans, reqs)
	c, err := sftp.NewClient(client, sftp.UseConcurrentWrites(true))
	if err != nil {
		client.Close()
		return nil, "", &Problem{"offsite_failed", "The server has no SFTP.", "Turn SFTP on there."}
	}
	p := &sftpPlace{conn: client, c: c, folder: o.Folder}
	if p.folder == "" {
		p.folder = "."
	}
	if fi, err := c.Stat(p.folder); err != nil || !fi.IsDir() {
		if err := c.MkdirAll(p.folder); err != nil {
			p.Close()
			return nil, "", err
		}
	}
	return p, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(seen))), nil
}

func signInProblem(err error) error {
	var p *Problem
	switch {
	case errors.As(err, &p):
		return p
	case strings.Contains(err.Error(), "unable to authenticate"):
		return &Problem{"sign_in_failed", "The server did not accept the sign-in.", "Check the user name and the password. With a key, check that its line is in ~/.ssh/authorized_keys there."}
	case strings.Contains(err.Error(), "no common algorithm for host key"):
		return &Problem{"host_key_changed", "The server shows another key than before.", "When you set the server up again, trust the new key. If you did not, somebody may be between you and it."}
	}
	return err
}

func (p *sftpPlace) Close() error { return errors.Join(p.c.Close(), p.conn.Close()) }

func (p *sftpPlace) Put(_ context.Context, name string, r io.Reader) error {
	part, dst := path.Join(p.folder, name+".part"), path.Join(p.folder, name)
	f, err := p.c.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}
	_ = f.Chmod(0o600) // not every server can
	_, err = f.ReadFrom(r)
	if err == nil {
		if _, ok := p.c.HasExtension("fsync@openssh.com"); ok {
			err = f.Sync()
		}
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		if err = p.c.PosixRename(part, dst); err != nil {
			_ = p.c.Remove(dst)
			err = p.c.Rename(part, dst)
		}
	}
	if err != nil {
		_ = p.c.Remove(part)
	}
	return err
}

func (p *sftpPlace) Get(_ context.Context, name string) (io.ReadCloser, error) {
	f, err := p.c.Open(path.Join(p.folder, name))
	if err != nil {
		return nil, err
	}
	// Several reads at a time: WriteTo asks for the next parts before the first is here.
	pr, pw := io.Pipe()
	go func() {
		_, err := f.WriteTo(pw)
		f.Close()
		pw.CloseWithError(err)
	}()
	return pr, nil
}

func (p *sftpPlace) List(ctx context.Context) ([]Copy, error) {
	fis, err := p.c.ReadDirContext(ctx, p.folder)
	if err != nil {
		return nil, err
	}
	out := []Copy{}
	for _, fi := range fis {
		if fi.Mode().IsRegular() {
			out = append(out, Copy{Name: fi.Name(), Size: fi.Size()})
		}
	}
	return out, nil
}

func (p *sftpPlace) Delete(_ context.Context, name string) error {
	return p.c.Remove(path.Join(p.folder, name))
}
