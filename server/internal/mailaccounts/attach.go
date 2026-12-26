package mailaccounts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/files"
	"acorn/internal/mailbox"
	"acorn/internal/tools"
	"acorn/internal/uploads"
)

// Limits of the files of one mail. On its way a file grows by a third, and
// many servers take 25 MB for the whole mail.
const (
	maxOutFiles = 10
	maxOutBytes = 18 << 20
)

// extras are the files and the hidden recipients of a mail to write.
type extras struct {
	Bcc, Files []string
}

func (e extras) any() bool { return len(e.Bcc)+len(e.Files) > 0 }

// attach copies files of a bot, before anybody is asked: what the user opens
// on the card is what goes out, also when the bot changes its file meanwhile.
// The paths follow the same rules as those of attach_file.
func (s *Service) attach(ctx context.Context, call tools.Call, paths []string) (out []approvals.EmailFile, err error) {
	if len(paths) == 0 {
		return nil, nil
	}
	if len(paths) > maxOutFiles {
		return nil, errorf("A mail can carry %d files at most.", maxOutFiles)
	}
	b, err := s.Store.Bot(ctx, call.BotID)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			s.dropCopies(out)
			out = nil
		}
	}()
	room := int64(maxOutBytes)
	for _, p := range paths {
		_, rel, root, err := s.Files.BotPath(b.Handle, b.ID, p)
		if errors.Is(err, files.ErrOutside) {
			return out, errorf("%s is outside your home folder and the shared folder; copy it there first.", p)
		}
		if err != nil {
			return out, errorf("%s: %v", p, err)
		}
		f, fi, err := root.Open(rel)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return out, errorf("%s does not exist.", p)
		case err != nil:
			return out, errorf("%s cannot be read.", p)
		}
		c, err := func() (approvals.EmailFile, error) {
			defer f.Close()
			if !fi.Mode().IsRegular() {
				return approvals.EmailFile{}, errorf("%s is not a regular file.", p)
			}
			if fi.Size() > room {
				return approvals.EmailFile{}, tooBig()
			}
			return s.keepFile(ctx, path.Base(rel), f, room)
		}()
		if err != nil {
			return out, err
		}
		out, room = append(out, c), room-c.Size
	}
	return out, nil
}

func tooBig() error {
	return errorf("The files are too large: a mail can carry %d MB in all.", maxOutBytes>>20)
}

func (s *Service) uploads() uploads.Box { return uploads.Box{Store: s.Store, Files: s.Files} }

// keepFile makes the copy of one file.
func (s *Service) keepFile(ctx context.Context, name string, r io.Reader, room int64) (approvals.EmailFile, error) {
	h := sha256.New()
	up, err := s.uploads().Keep(ctx, name, "", io.TeeReader(r, h), room)
	if err != nil {
		return approvals.EmailFile{}, errorf("The file %s could not be copied: %v", uploads.CleanName(name), err)
	}
	return approvals.EmailFile{AttachmentRef: up.AttachmentRef, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// dropCopies removes copies that no card names.
func (s *Service) dropCopies(l []approvals.EmailFile) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for _, f := range l {
		if err := s.uploads().DropUnused(ctx, f.ID); err != nil {
			s.Log.Warn("mail: the copy of a file was not removed", "upload", f.ID, "err", err)
		}
	}
}

// attachments reads the copies for sending. A copy that is not what the user
// saw stops the mail.
func (s *Service) attachments(ctx context.Context, l []approvals.EmailFile) ([]mailbox.Attachment, error) {
	var out []mailbox.Attachment
	for _, f := range l {
		up, err := s.Store.Upload(ctx, f.ID)
		if err != nil {
			return nil, errorf("The copy of %s is gone.", f.Name)
		}
		data, err := os.ReadFile(up.Path)
		if err != nil {
			return nil, errorf("The copy of %s cannot be read.", f.Name)
		}
		if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != f.SHA256 {
			return nil, errorf("%s is no longer the file that the user was shown.", f.Name)
		}
		out = append(out, mailbox.Attachment{Name: f.Name, Type: f.MimeType, Data: data})
	}
	return out, nil
}

// draftExtras reads what only the draft on the server knows: its hidden
// recipients and its files, which are copied.
func (s *Service) draftExtras(ctx context.Context, account string, m storedMail) (bcc []string, out []approvals.EmailFile, err error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	defer func() {
		if err != nil {
			s.dropCopies(out)
			out = nil
		}
	}()
	err = s.with(ctx, account, func(c *mailbox.Conn) error {
		for _, p := range m.Places {
			if p.Role != mailbox.RoleDrafts {
				continue
			}
			uids, err := s.present(ctx, c, account, p.Folder, []uint32{p.UID}, false)
			if err != nil && !errors.Is(err, ErrMoved) {
				return err
			}
			if len(uids) == 0 {
				continue
			}
			l, _, err := c.Messages(uids)
			if err != nil {
				return err
			}
			if len(l) != 1 {
				return errorf("The draft could not be read. The user can send it in their mail program.")
			}
			if bcc, err = approvals.CleanAddresses(l[0].Bcc); err != nil {
				return modelError{plainError(err)}
			}
			if len(l[0].Files) > maxOutFiles {
				return errorf("The draft has %d files, and Acorn sends %d at most. The user can send it in their mail program.", len(l[0].Files), maxOutFiles)
			}
			room := maxOutBytes
			for i, f := range l[0].Files {
				data, err := c.File(p.UID, f, room)
				if errors.Is(err, mailbox.ErrTooBig) {
					return tooBig()
				}
				if err != nil {
					return err
				}
				name := f.Name
				if strings.TrimSpace(name) == "" {
					name = fmt.Sprintf("attachment %d", i+1)
				}
				kept, err := s.keepFile(ctx, name, strings.NewReader(string(data)), int64(room))
				if err != nil {
					return err
				}
				out, room = append(out, kept), room-len(data)
			}
			return nil
		}
		return errGoneMail
	})
	return bcc, out, err
}

// cleanBcc reads hidden recipients and leaves out those who get the mail
// openly.
func cleanBcc(bcc, to, cc []string) ([]string, error) {
	l, err := approvals.CleanAddresses(bcc)
	if err != nil {
		return nil, modelError{plainError(err)}
	}
	return hiddenOnly(l, to, cc), nil
}

// hiddenOnly leaves out those of the hidden recipients who get the mail openly.
func hiddenOnly(bcc, to, cc []string) []string {
	return slices.DeleteFunc(bcc, func(x string) bool { return slices.Contains(to, x) || slices.Contains(cc, x) })
}

// moreTime is what the files of a mail need on a slow line.
func moreTime(raw []byte) time.Duration {
	return time.Duration(len(raw)/(100<<10)) * time.Second
}

// got says who a mail went to, so that the bot does not tell others about a
// hidden recipient.
func got(m approvals.Email) string {
	who := strings.Join(slices.Concat(m.To, m.Cc), ", ")
	if len(m.Bcc) > 0 {
		who += " and hidden from the others (Bcc) to " + strings.Join(m.Bcc, ", ")
	}
	return who
}

func withFiles(files []approvals.EmailFile) string {
	if len(files) == 0 {
		return ""
	}
	return " with " + approvals.FilesText(files)
}
