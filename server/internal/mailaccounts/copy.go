package mailaccounts

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"acorn/internal/mailbox"
)

// Folder is the folder of the data folder with the local copy of mail. It is
// left out of backups: everything in it can be fetched again.
const Folder = "mail-copy"

// copySchema is the number of the layout. A copy of the layout before it gets
// the new column; any other is thrown away and fetched again.
const copySchema = 3

const copyTables = `
CREATE TABLE mails (
	n           INTEGER PRIMARY KEY,
	id          TEXT NOT NULL UNIQUE,
	account     TEXT NOT NULL,
	message_id  TEXT NOT NULL,
	in_reply_to TEXT NOT NULL,
	refs        TEXT NOT NULL,
	sender      TEXT NOT NULL,
	recipients  TEXT NOT NULL,
	cc          TEXT NOT NULL,
	reply_to    TEXT NOT NULL,
	subject     TEXT NOT NULL,
	at          INTEGER NOT NULL,
	written     INTEGER NOT NULL,
	text        TEXT NOT NULL,
	cut         INTEGER NOT NULL,
	files       TEXT NOT NULL,
	hold        INTEGER NOT NULL DEFAULT 0,
	forged      INTEGER NOT NULL DEFAULT 0,
	bcc         TEXT NOT NULL DEFAULT '[]'
);
CREATE INDEX mails_account ON mails(account, at);
CREATE INDEX mails_message ON mails(message_id);
CREATE TABLE refs (ref TEXT NOT NULL, n INTEGER NOT NULL, PRIMARY KEY (ref, n)) WITHOUT ROWID;
CREATE INDEX refs_n ON refs(n);
CREATE TABLE places (
	account TEXT NOT NULL,
	folder  TEXT NOT NULL,
	uid     INTEGER NOT NULL,
	n       INTEGER NOT NULL,
	flags   TEXT NOT NULL,
	PRIMARY KEY (account, folder, uid)
) WITHOUT ROWID;
CREATE INDEX places_n ON places(n);
CREATE TABLE folders (
	account  TEXT NOT NULL,
	name     TEXT NOT NULL,
	role     TEXT NOT NULL,
	delim    TEXT NOT NULL,
	virtual  INTEGER NOT NULL,
	validity INTEGER NOT NULL DEFAULT 0,
	uid_next INTEGER NOT NULL DEFAULT 0,
	messages INTEGER NOT NULL DEFAULT 0,
	flags_at INTEGER NOT NULL DEFAULT 0,
	since    INTEGER NOT NULL DEFAULT 0,
	skipped  TEXT NOT NULL DEFAULT '[]',
	PRIMARY KEY (account, name)
) WITHOUT ROWID;
CREATE TABLE accounts (id TEXT PRIMARY KEY, complete INTEGER NOT NULL DEFAULT 0, checked INTEGER NOT NULL DEFAULT 0, since INTEGER NOT NULL DEFAULT 0) WITHOUT ROWID;
CREATE VIRTUAL TABLE mails_fts USING fts5(subject, people, text, files, content='', contentless_delete=1, tokenize='unicode61 remove_diacritics 2');
`

// mailCopy is the local copy of mail.
type mailCopy struct{ db *sql.DB }

func openCopy(ctx context.Context, dataDir string) (*mailCopy, error) {
	dir := filepath.Join(dataDir, Folder)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	path := filepath.Join(dir, "mail.db")
	c, err := openCopyAt(ctx, path)
	if err == nil || !useless(err) {
		return c, err
	}
	for _, end := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(path + end); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return openCopyAt(ctx, path)
}

var errOtherLayout = errors.New("the copy of mail has another layout")

// useless reports a file that can only be made anew. A full disk or a stop in
// the middle says nothing about the file. SQLITE_ERROR means that the tables
// are not those of the layout: 0.3.0 left some of them without a number when
// it was stopped while it made them.
func useless(err error) bool {
	var e *sqlite.Error
	if errors.As(err, &e) {
		switch e.Code() & 0xff { // the rest names the kind
		case sqlite3.SQLITE_CORRUPT, sqlite3.SQLITE_NOTADB, sqlite3.SQLITE_ERROR:
			return true
		}
	}
	return errors.Is(err, errOtherLayout)
}

func openCopyAt(ctx context.Context, path string) (*mailCopy, error) {
	q := url.Values{}
	for _, p := range []string{"busy_timeout(10000)", "auto_vacuum(2)", "journal_mode(WAL)", "synchronous(NORMAL)", "secure_delete(1)"} {
		q.Add("_pragma", p)
	}
	q.Set("_txlock", "immediate")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	fail := func(err error) (*mailCopy, error) { db.Close(); return nil, err }
	var v int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v); err != nil {
		return fail(err)
	}
	switch v {
	case copySchema:
	case 0:
		if _, err := db.ExecContext(ctx, fmt.Sprintf("BEGIN; %s PRAGMA user_version = %d; COMMIT;", copyTables, copySchema)); err != nil {
			return fail(err)
		}
	case 2:
		// Drafts are the mails that can have Bcc: those are read once more.
		if _, err := db.ExecContext(ctx, fmt.Sprintf(`BEGIN;
			ALTER TABLE mails ADD COLUMN bcc TEXT NOT NULL DEFAULT '[]';
			DELETE FROM places WHERE EXISTS (SELECT 1 FROM folders f WHERE f.account = places.account AND f.name = places.folder AND f.role = 'drafts');
			UPDATE folders SET validity = 0, uid_next = 0, messages = 0 WHERE role = 'drafts';
			PRAGMA user_version = %d; COMMIT;`, copySchema)); err != nil {
			return fail(err)
		}
	default:
		return fail(fmt.Errorf("%w: %d", errOtherLayout, v))
	}
	_ = os.Chmod(path, 0o600)
	return &mailCopy{db}, nil
}

func (c *mailCopy) tx(ctx context.Context, f func(tx *sql.Tx) error) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

func list(s string) (out []string) { _ = json.Unmarshal([]byte(s), &out); return out }

func unix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func fromUnix(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(v, 0).UTC()
}

func mailID(account, key string) string {
	sum := sha256.Sum256([]byte(account + "\x00" + key))
	return "m" + hex.EncodeToString(sum[:8])
}

// folderState is a folder and how far it is copied.
type folderState struct {
	mailbox.Folder
	mailbox.Status
	FlagsAt time.Time
	Since   time.Time
	Skipped []uint32
}

func (c *mailCopy) folders(ctx context.Context, account string) (out []folderState, err error) {
	rows, err := c.db.QueryContext(ctx, `SELECT name, role, delim, virtual, validity, uid_next, messages, flags_at, since, skipped FROM folders WHERE account = ? ORDER BY role <> 'inbox', name`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f folderState
		var flagsAt, since int64
		var skipped string
		if err := rows.Scan(&f.Name, &f.Role, &f.Delim, &f.Virtual, &f.Validity, &f.UIDNext, &f.Messages, &flagsAt, &since, &skipped); err != nil {
			return nil, err
		}
		f.FlagsAt, f.Since = fromUnix(flagsAt), fromUnix(since)
		_ = json.Unmarshal([]byte(skipped), &f.Skipped)
		out = append(out, f)
	}
	return out, rows.Err()
}

// setFolders notes which folders there are and forgets the mails of those
// that are gone.
func (c *mailCopy) setFolders(ctx context.Context, account string, list []mailbox.Folder) error {
	return c.tx(ctx, func(tx *sql.Tx) error {
		names := make([]string, 0, len(list))
		for _, f := range list {
			names = append(names, f.Name)
			if _, err := tx.ExecContext(ctx, `INSERT INTO folders (account, name, role, delim, virtual) VALUES (?, ?, ?, ?, ?)
				ON CONFLICT(account, name) DO UPDATE SET role = excluded.role, delim = excluded.delim, virtual = excluded.virtual`, account, f.Name, f.Role, f.Delim, f.Virtual); err != nil {
				return err
			}
		}
		for _, t := range []string{"places WHERE account = ? AND folder", "folders WHERE account = ? AND name"} {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+t+` NOT IN (SELECT value FROM json_each(?))`, account, js(names)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (c *mailCopy) saveFolder(ctx context.Context, account string, f folderState) error {
	return saveFolder(ctx, c.db, account, f)
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func saveFolder(ctx context.Context, db execer, account string, f folderState) error {
	_, err := db.ExecContext(ctx, `UPDATE folders SET validity = ?, uid_next = ?, messages = ?, flags_at = ?, since = ?, skipped = ? WHERE account = ? AND name = ?`,
		f.Validity, f.UIDNext, f.Messages, unix(f.FlagsAt), unix(f.Since), js(f.Skipped), account, f.Name)
	return err
}

// renumber forgets the places in a folder that has a new validity: the server
// gave its mails new numbers. The new validity is saved at once, because the
// places that are added from here on count with it. Everything else of the
// folder says "complete" and waits for the end of the copy.
func (c *mailCopy) renumber(ctx context.Context, account string, f folderState, validity uint32) (folderState, error) {
	f = folderState{Folder: f.Folder, Status: mailbox.Status{Validity: validity}}
	err := c.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM places WHERE account = ? AND folder = ?`, account, f.Name); err != nil {
			return err
		}
		return saveFolder(ctx, tx, account, f)
	})
	return f, err
}

type place struct {
	Folder string
	UID    uint32
	Flags  []string
	Role   string
}

// places lists what is copied of a folder: uid → flags. held names those that
// were only fetched for a search on the server.
func (c *mailCopy) places(ctx context.Context, account, folder string) (flags map[uint32]string, held map[uint32]bool, err error) {
	rows, err := c.db.QueryContext(ctx, `SELECT p.uid, p.flags, m.hold FROM places p JOIN mails m ON m.n = p.n WHERE p.account = ? AND p.folder = ?`, account, folder)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	flags, held = map[uint32]string{}, map[uint32]bool{}
	for rows.Next() {
		var uid uint32
		var f string
		var hold int64
		if err := rows.Scan(&uid, &f, &hold); err != nil {
			return nil, nil, err
		}
		flags[uid] = f
		if hold > 0 {
			held[uid] = true
		}
	}
	return flags, held, rows.Err()
}

func (c *mailCopy) removePlaces(ctx context.Context, account, folder string, uids []uint32) error {
	if len(uids) == 0 {
		return nil
	}
	_, err := c.db.ExecContext(ctx, `DELETE FROM places WHERE account = ? AND folder = ? AND uid IN (SELECT value FROM json_each(?))`, account, folder, js(uids))
	return err
}

func (c *mailCopy) setFlags(ctx context.Context, account, folder string, flags map[uint32]string) error {
	if len(flags) == 0 {
		return nil
	}
	return c.tx(ctx, func(tx *sql.Tx) error {
		st, err := tx.PrepareContext(ctx, `UPDATE places SET flags = ? WHERE account = ? AND folder = ? AND uid = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		for uid, f := range flags {
			if _, err := st.ExecContext(ctx, f, account, folder, uid); err != nil {
				return err
			}
		}
		return nil
	})
}

// flagText keeps the flags that matter, in a fixed order.
func flagText(flags []string) string {
	var out []string
	for _, f := range flags {
		switch f := strings.ToLower(f); f {
		case "\\seen", "\\flagged", "\\answered", "\\draft", "\\deleted":
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

// add stores mails of a folder. hold is set for mails outside the window
// that a search on the server brought.
func (c *mailCopy) add(ctx context.Context, account, folder string, ms []mailbox.Message, hold time.Time) (ids []string, err error) {
	err = c.tx(ctx, func(tx *sql.Tx) error {
		for _, m := range ms {
			id := mailID(account, m.Key)
			ids = append(ids, id)
			at := m.At
			if at.IsZero() {
				at = m.Date
			}
			var n int64
			err := tx.QueryRowContext(ctx, `SELECT n FROM mails WHERE id = ?`, id).Scan(&n)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				res, err := tx.ExecContext(ctx, `INSERT INTO mails (id, account, message_id, in_reply_to, refs, sender, recipients, cc, reply_to, subject, at, written, text, cut, files, hold, forged, bcc)
					VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, id, account, m.MessageID, m.InReplyTo, js(m.Refs), js(m.From), js(m.To), js(m.Cc), js(m.ReplyTo), m.Subject,
					unix(at), unix(m.Date), m.Text, m.Cut, js(m.Files), unix(hold), m.Forged, js(m.Bcc))
				if err != nil {
					return err
				}
				if n, err = res.LastInsertId(); err != nil {
					return err
				}
				var files []string
				for _, f := range m.Files {
					files = append(files, f.Name)
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO mails_fts (rowid, subject, people, text, files) VALUES (?,?,?,?,?)`, n, m.Subject,
					strings.Join(slices.Concat(m.From, m.To, m.Cc), "\n"), m.Text, strings.Join(files, "\n")); err != nil {
					return err
				}
				for _, r := range slices.Concat(m.Refs, []string{m.InReplyTo}) {
					if r == "" {
						continue
					}
					if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO refs (ref, n) VALUES (?, ?)`, r, n); err != nil {
						return err
					}
				}
			case err != nil:
				return err
			case hold.IsZero(): // it is in the window now
				if _, err := tx.ExecContext(ctx, `UPDATE mails SET hold = 0, bcc = ? WHERE n = ?`, js(m.Bcc), n); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO places (account, folder, uid, n, flags) VALUES (?,?,?,?,?)`, account, folder, m.UID, n, flagText(m.Flags)); err != nil {
				return err
			}
		}
		return nil
	})
	return ids, err
}

// holdFor is how long the copy keeps a mail that it holds outside of the
// window: for a search on the server, or because it is in the bin.
const holdFor = 7 * 24 * time.Hour

// clean removes mails that are in no folder any more, and those that were
// held long enough. Nobody looks into the bin and into spam after a move, so
// a mail that is only there is held from now on.
func (c *mailCopy) clean(ctx context.Context, account string, now time.Time) error {
	err := c.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE mails SET hold = ?2 WHERE hold = 0
			AND n IN (SELECT p.n FROM places p JOIN folders f ON f.account = p.account AND f.name = p.folder WHERE p.account = ?1 AND f.role IN ('junk', 'trash'))
			AND NOT EXISTS (SELECT 1 FROM places p JOIN folders f ON f.account = p.account AND f.name = p.folder WHERE p.n = mails.n AND f.role NOT IN ('junk', 'trash'))`, account, unix(now)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM places WHERE account = ? AND n IN (SELECT n FROM mails WHERE account = ? AND hold > 0 AND hold < ?)`, account, account, unix(now.Add(-holdFor))); err != nil {
			return err
		}
		return dropMails(ctx, tx, `account = ? AND NOT EXISTS (SELECT 1 FROM places p WHERE p.n = mails.n)`, account)
	})
	if err == nil {
		_, err = c.db.ExecContext(ctx, `PRAGMA incremental_vacuum`)
	}
	return err
}

func dropMails(ctx context.Context, tx *sql.Tx, where string, args ...any) error {
	for _, q := range []string{`DELETE FROM mails_fts WHERE rowid IN (SELECT n FROM mails WHERE ` + where + `)`,
		`DELETE FROM refs WHERE n IN (SELECT n FROM mails WHERE ` + where + `)`, `DELETE FROM mails WHERE ` + where} {
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			return err
		}
	}
	return nil
}

// forget removes everything of an account.
func (c *mailCopy) forget(ctx context.Context, account string) error {
	err := c.tx(ctx, func(tx *sql.Tx) error {
		if err := dropMails(ctx, tx, `account = ?`, account); err != nil {
			return err
		}
		for _, q := range []string{`DELETE FROM places WHERE account = ?`, `DELETE FROM folders WHERE account = ?`, `DELETE FROM accounts WHERE id = ?`} {
			if _, err := tx.ExecContext(ctx, q, account); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	_, _ = c.db.ExecContext(ctx, `INSERT INTO mails_fts(mails_fts) VALUES ('optimize')`) // the index forgets the words, too
	_, _ = c.db.ExecContext(ctx, `PRAGMA incremental_vacuum`)
	_, err = c.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	return err
}

// keepOnly removes the copies of accounts that are not in the list.
func (c *mailCopy) keepOnly(ctx context.Context, ids []string) error {
	rows, err := c.db.QueryContext(ctx, `SELECT DISTINCT account FROM folders UNION SELECT DISTINCT account FROM mails`)
	if err != nil {
		return err
	}
	var gone []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		if !slices.Contains(ids, id) {
			gone = append(gone, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range gone {
		if err := c.forget(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// progress of the copy of an account.
type copyState struct {
	Complete bool      // everything since Since is there
	Checked  time.Time // last look at all folders
	Since    time.Time
	Mails    int
}

func (c *mailCopy) state(ctx context.Context, account string) (s copyState) {
	var checked, since int64
	_ = c.db.QueryRowContext(ctx, `SELECT complete, checked, since FROM accounts WHERE id = ?`, account).Scan(&s.Complete, &checked, &since)
	_ = c.db.QueryRowContext(ctx, `SELECT count(*) FROM mails WHERE account = ?`, account).Scan(&s.Mails)
	s.Checked, s.Since = fromUnix(checked), fromUnix(since)
	return s
}

func (c *mailCopy) setState(ctx context.Context, account string, s copyState) error {
	_, err := c.db.ExecContext(ctx, `INSERT OR REPLACE INTO accounts (id, complete, checked, since) VALUES (?,?,?,?)`, account, s.Complete, unix(s.Checked), unix(s.Since))
	return err
}

// --- reading ---

// storedMail is a mail of the copy.
type storedMail struct {
	n                         int64
	ID, Account               string
	MessageID, InReplyTo      string
	Refs                      []string
	From, To, Cc, Bcc         []string
	ReplyTo                   []string
	Subject                   string
	At, Written               time.Time
	Text                      string
	Cut                       bool
	Files                     []mailbox.File
	Places                    []place
	Unread, Flagged, Answered bool
	Forged                    bool
}

const mailCols = `m.n, m.id, m.account, m.message_id, m.in_reply_to, m.refs, m.sender, m.recipients, m.cc, m.reply_to, m.subject, m.at, m.written, m.text, m.cut, m.files, m.forged, m.bcc`

func (c *mailCopy) query(ctx context.Context, q string, args ...any) ([]storedMail, error) {
	rows, err := c.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []storedMail
	for rows.Next() {
		var m storedMail
		var refs, from, to, cc, bcc, reply, files string
		var at, written int64
		if err := rows.Scan(&m.n, &m.ID, &m.Account, &m.MessageID, &m.InReplyTo, &refs, &from, &to, &cc, &reply, &m.Subject, &at, &written, &m.Text, &m.Cut, &files, &m.Forged, &bcc); err != nil {
			return nil, err
		}
		m.Refs, m.From, m.To, m.Cc, m.Bcc, m.ReplyTo = list(refs), list(from), list(to), list(cc), list(bcc), list(reply)
		m.At, m.Written = fromUnix(at), fromUnix(written)
		_ = json.Unmarshal([]byte(files), &m.Files)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		if err := c.where(ctx, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (c *mailCopy) where(ctx context.Context, m *storedMail) error {
	rows, err := c.db.QueryContext(ctx, `SELECT p.folder, p.uid, p.flags, f.role FROM places p JOIN folders f ON f.account = p.account AND f.name = p.folder WHERE p.n = ? ORDER BY f.role = 'all', f.role <> 'inbox', p.folder`, m.n)
	if err != nil {
		return err
	}
	defer rows.Close()
	seen := true
	for rows.Next() {
		var p place
		var flags string
		if err := rows.Scan(&p.Folder, &p.UID, &flags, &p.Role); err != nil {
			return err
		}
		p.Flags = strings.Fields(flags)
		seen = seen && slices.Contains(p.Flags, "\\seen")
		m.Flagged = m.Flagged || slices.Contains(p.Flags, "\\flagged")
		m.Answered = m.Answered || slices.Contains(p.Flags, "\\answered")
		m.Places = append(m.Places, p)
	}
	m.Unread = !seen
	return rows.Err()
}

// unread counts the unread mails of each folder.
func (c *mailCopy) unread(ctx context.Context, account string) (map[string]int, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT folder, count(*) FROM places WHERE account = ? AND flags NOT LIKE '%seen%' GROUP BY folder`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var name string
		var n int
		if err := rows.Scan(&name, &n); err != nil {
			return nil, err
		}
		out[name] = n
	}
	return out, rows.Err()
}

// mail returns a mail when it is in one of the accounts.
func (c *mailCopy) mail(ctx context.Context, accounts []string, id string) (storedMail, bool, error) {
	l, err := c.query(ctx, `SELECT `+mailCols+` FROM mails m WHERE m.id = ? AND m.account IN (SELECT value FROM json_each(?))`, strings.TrimSpace(id), js(accounts))
	if err != nil || len(l) == 0 {
		return storedMail{}, false, err
	}
	return l[0], true, nil
}

// byMessageID finds the copies of a mail in an account.
func (c *mailCopy) byMessageID(ctx context.Context, account, messageID string) ([]storedMail, error) {
	return c.query(ctx, `SELECT `+mailCols+` FROM mails m WHERE m.account = ? AND m.message_id = ?`, account, messageID)
}

// thread returns the other mails of a conversation in the account, oldest
// first.
func (c *mailCopy) thread(ctx context.Context, m storedMail, limit int) ([]storedMail, error) {
	known := map[string]bool{}
	add := func(l ...string) (fresh bool) {
		for _, x := range l {
			if x != "" && !known[x] && len(known) < 500 {
				known[x], fresh = true, true
			}
		}
		return fresh
	}
	add(slices.Concat(m.Refs, []string{m.MessageID, m.InReplyTo})...)
	var out []storedMail
	for range 4 {
		var keys []string
		for k := range known {
			keys = append(keys, k)
		}
		l, err := c.query(ctx, `SELECT `+mailCols+` FROM mails m WHERE m.account = ?1 AND (m.message_id IN (SELECT value FROM json_each(?2))
			OR m.n IN (SELECT n FROM refs WHERE ref IN (SELECT value FROM json_each(?2)))) ORDER BY m.at DESC LIMIT ?3`, m.Account, js(keys), limit)
		if err != nil {
			return nil, err
		}
		out = l
		fresh := false
		for _, x := range l {
			fresh = add(slices.Concat(x.Refs, []string{x.MessageID, x.InReplyTo})...) || fresh
		}
		if !fresh {
			break
		}
	}
	slices.Reverse(out)
	return out, nil
}

// find is what a search looks for.
type find struct {
	Words    string
	From, To string
	Subject  string
	Folder   string // a name or a role
	Since    time.Time
	Before   time.Time
	Unread   bool
	Files    bool
	Limit    int
	Skip     int
}

// cameOrWent is the condition for mail that somebody got: no draft, no spam,
// not in the bin.
const cameOrWent = `EXISTS (SELECT 1 FROM places p JOIN folders f ON f.account = p.account AND f.name = p.folder WHERE p.n = m.n AND f.role NOT IN ('drafts', 'junk', 'trash'))`

// terms makes full text terms of what someone typed: every word must be
// there, the last letters may be missing. "…" keeps words together.
func terms(s string) string {
	var out []string
	add := func(t string, prefix bool) {
		t = strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) {
				return r
			}
			return ' '
		}, t))
		if t == "" {
			return
		}
		t = `"` + t + `"`
		if prefix {
			t += "*"
		}
		out = append(out, t)
	}
	for i, part := range strings.Split(strings.NewReplacer("“", `"`, "”", `"`, "„", `"`).Replace(s), `"`) {
		if i%2 == 1 {
			add(part, false)
			continue
		}
		for _, w := range strings.Fields(part) {
			switch w {
			case "AND", "OR", "NOT":
			default:
				add(w, true)
			}
		}
	}
	return strings.Join(out, " ")
}

func like(s string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(s)) + "%"
}

// names is the condition that one of the people in a column has a piece of
// text. The columns are JSON, which writes <, > and & in another way.
func names(column string) string {
	return `EXISTS (SELECT 1 FROM json_each(m.` + column + `) WHERE value LIKE ? ESCAPE '\')`
}

func (c *mailCopy) search(ctx context.Context, accounts []string, f find) ([]storedMail, int, error) {
	where := []string{`m.account IN (SELECT value FROM json_each(?))`}
	args := []any{js(accounts)}
	cond := func(q string, a ...any) { where, args = append(where, q), append(args, a...) }
	if t := terms(f.Words); t != "" {
		cond(`m.n IN (SELECT rowid FROM mails_fts WHERE mails_fts MATCH ?)`, t)
	}
	if f.From != "" {
		cond(names("sender"), like(f.From))
	}
	if f.To != "" {
		cond(`(`+names("recipients")+` OR `+names("cc")+`)`, like(f.To), like(f.To))
	}
	if t := terms(f.Subject); t != "" {
		cond(`m.n IN (SELECT rowid FROM mails_fts WHERE mails_fts MATCH ?)`, "subject : ("+t+")")
	}
	if f.Folder != "" {
		cond(`m.n IN (SELECT p.n FROM places p JOIN folders f ON f.account = p.account AND f.name = p.folder WHERE f.name = ? COLLATE NOCASE OR f.role = ?)`, f.Folder, strings.ToLower(f.Folder))
	} else {
		cond(cameOrWent)
	}
	if !f.Since.IsZero() {
		cond(`m.at >= ?`, unix(f.Since))
	}
	if !f.Before.IsZero() {
		cond(`m.at < ?`, unix(f.Before))
	}
	if f.Unread {
		cond(`NOT EXISTS (SELECT 1 FROM places p WHERE p.n = m.n AND p.flags LIKE '%seen%')`)
	}
	if f.Files {
		cond(`m.files LIKE '%"path"%' AND EXISTS (SELECT 1 FROM json_each(m.files) j WHERE coalesce(json_extract(j.value, '$.inline'), 0) = 0)`)
	}
	w := strings.Join(where, " AND ")
	var total int
	if err := c.db.QueryRowContext(ctx, `SELECT count(*) FROM mails m WHERE `+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	out, err := c.query(ctx, `SELECT `+mailCols+` FROM mails m WHERE `+w+` ORDER BY m.at DESC, m.n DESC LIMIT ? OFFSET ?`, append(args, f.Limit, f.Skip)...)
	return out, total, err
}
