// Package store keeps Acorn's state in one SQLite file (modernc.org/sqlite,
// pure Go, WAL mode). Each file of this package is the repository for one
// group of protocol objects.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	_ "modernc.org/sqlite" // driver "sqlite"

	"acorn/internal/domain"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("store: not found")

// ErrConflict is returned when a unique value is taken.
var ErrConflict = errors.New("store: already exists")

// ErrNoSealer is returned when a value must be sealed but no sealer is set.
var ErrNoSealer = errors.New("store: no sealer configured")

// Sealer encrypts values at rest (secrets, API keys, OAuth tokens).
// The real one lives in internal/vault.
type Sealer interface {
	Seal(plain []byte) ([]byte, error)
	Open(sealed []byte) ([]byte, error)
}

// Store is the SQLite database.
type Store struct {
	db     *sql.DB
	sealer Sealer
}

// Open opens (and migrates) the database at path.
func Open(ctx context.Context, path string, sealer Sealer) (*Store, error) {
	return openWith(ctx, path, sealer, migrations)
}

func openWith(ctx context.Context, path string, sealer Sealer, migrations []string) (*Store, error) {
	s, err := open(path, sealer)
	if err != nil {
		return nil, err
	}
	if err := s.migrate(ctx, migrations); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// OpenExisting opens the database at path and leaves its form as it is, for
// commands that run beside a server of maybe another version. SchemaVersion
// says which form it has.
func OpenExisting(ctx context.Context, path string, sealer Sealer) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err // SQLite would make a new one
	}
	s, err := open(path, sealer)
	if err != nil {
		return nil, err
	}
	if _, err := s.SchemaVersion(ctx); err != nil {
		s.Close()
		return nil, fmt.Errorf("read the database: %w", err)
	}
	return s, nil
}

func open(path string, sealer Sealer) (*Store, error) {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(10000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Set("_txlock", "immediate")
	db, err := sql.Open("sqlite", fileURI(path)+"?"+q.Encode())
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	db.SetMaxOpenConns(8)
	return &Store{db: db, sealer: sealer}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// DB exposes the handle for packages that need raw access in tests.
func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) seal(v []byte) ([]byte, error) {
	if s.sealer == nil {
		return nil, ErrNoSealer
	}
	return s.sealer.Seal(v)
}

func (s *Store) open(v []byte) ([]byte, error) {
	if s.sealer == nil {
		return nil, ErrNoSealer
	}
	return s.sealer.Open(v)
}

type queryer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// tx runs fn in a write transaction.
func (s *Store) tx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	t, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(t); err != nil {
		t.Rollback()
		return err
	}
	return t.Commit()
}

type scanner interface{ Scan(dest ...any) error }

// each calls read with every row of a query.
func each(ctx context.Context, q queryer, read func(scanner) error, query string, args ...any) error {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := read(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// list returns the rows of a query. No rows are an empty list and not nil:
// clients get [].
func list[T any](ctx context.Context, q queryer, scan func(scanner) (T, error), query string, args ...any) ([]T, error) {
	out := []T{}
	err := each(ctx, q, func(row scanner) error {
		v, err := scan(row)
		out = append(out, v)
		return err
	}, query, args...)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func scanText(row scanner) (s string, err error) {
	err = row.Scan(&s)
	return s, err
}

// textSet returns the values of a query for one column of text.
func textSet(ctx context.Context, q queryer, query string, args ...any) (map[string]bool, error) {
	l, err := list(ctx, q, scanText, query, args...)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, v := range l {
		out[v] = true
	}
	return out, nil
}

// inList is the condition that a column has one of the values that jsonList
// puts into its argument.
const inList = ` IN (SELECT value FROM json_each(?))`

func jsonList[T ~string](values []T) string { return toJSON(domain.NonNil(values)) }

// column reads a value of the database into a field of another type.
type column func(v any) error

// Scan implements sql.Scanner.
func (c column) Scan(v any) error { return c(v) }

// asTime reads a time that ms stored.
func asTime(t *time.Time) column {
	return func(v any) error {
		n, ok := v.(int64)
		if !ok {
			return fmt.Errorf("a %T is not a time", v)
		}
		*t = fromMs(n)
		return nil
	}
}

// asOptionalTime reads a time that msPtr stored (NULL = nil).
func asOptionalTime(t **time.Time) column {
	return func(v any) error {
		if v == nil {
			*t = nil
			return nil
		}
		*t = new(time.Time)
		return asTime(*t).Scan(v)
	}
}

// asJSON reads what toJSON stored into the value v points to. NULL and null
// leave that value as it is.
func asJSON(v any) column {
	return func(raw any) error {
		var b []byte
		switch raw := raw.(type) {
		case nil:
			return nil
		case string:
			b = []byte(raw)
		case []byte:
			b = raw
		}
		if string(b) == "null" {
			return nil
		}
		return json.Unmarshal(b, v)
	}
}

// rowErr says which row could not be read, and turns the error for no row
// into ErrNotFound.
func rowErr(what, id string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return fmt.Errorf("store: %s %s: %w", what, id, err)
}

func ms(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func msPtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return ms(*t)
}

func fromMs(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.UnixMilli(v).UTC()
}

func toJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("store: marshal %T: %v", v, err))
	}
	return string(b)
}

// jsonOrNull is the column of an optional object or of a list in which nil
// has a meaning of its own ("all").
func jsonOrNull(v any) any {
	if j := toJSON(v); j != "null" {
		return j
	}
	return nil
}

func rawOrNull(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return string(b)
}

// conflict turns the error for a unique value that is taken into ErrConflict.
func conflict(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return ErrConflict
	}
	return err
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func checkAffected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
