package domain

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// Optional holds a JSON field that can be missing, null, or a value.
// Set is true when the field was present in the JSON (even as null).
type Optional[T any] struct {
	Set   bool
	Null  bool
	Value T
}

// UnmarshalJSON implements json.Unmarshaler.
func (o *Optional[T]) UnmarshalJSON(b []byte) error {
	o.Set = true
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		o.Null = true
		return nil
	}
	return json.Unmarshal(b, &o.Value)
}

// Some returns a set Optional.
func Some[T any](v T) Optional[T] { return Optional[T]{Set: true, Value: v} }

// Ptr returns a pointer to v.
func Ptr[T any](v T) *T { return &v }

// StrPtr returns nil for an empty string, else a pointer to it.
func StrPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Deref returns *p or the zero value.
func Deref[T any](p *T) T {
	if p == nil {
		var z T
		return z
	}
	return *p
}

// NonNil returns s, or an empty slice when s is nil, so JSON shows [].
func NonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// Now is the current time in UTC with millisecond precision (what is stored).
func Now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var idState struct {
	sync.Mutex
	lastMs  uint64
	lastRnd [10]byte
}

// NewID returns a ULID: 26 characters, sortable by creation time,
// monotonic within one process.
func NewID() string {
	idState.Lock()
	ms := uint64(time.Now().UnixMilli())
	var rnd [10]byte
	if ms <= idState.lastMs {
		ms = idState.lastMs
		rnd = idState.lastRnd
		for i := len(rnd) - 1; i >= 0; i-- {
			rnd[i]++
			if rnd[i] != 0 {
				break
			}
		}
	} else {
		if _, err := rand.Read(rnd[:]); err != nil {
			panic(err)
		}
	}
	idState.lastMs, idState.lastRnd = ms, rnd
	idState.Unlock()

	var b [16]byte
	binary.BigEndian.PutUint16(b[0:2], uint16(ms>>32))
	binary.BigEndian.PutUint32(b[2:6], uint32(ms))
	copy(b[6:], rnd[:])
	return encodeBase32(b)
}

func encodeBase32(b [16]byte) string {
	// 128 bits -> 26 chars, first char holds 3 bits.
	var sb strings.Builder
	sb.Grow(26)
	hi := binary.BigEndian.Uint64(b[0:8])
	lo := binary.BigEndian.Uint64(b[8:16])
	for i := 25; i >= 0; i-- {
		shift := uint(i * 5)
		var v uint64
		switch {
		case shift >= 64:
			v = hi >> (shift - 64)
		case shift > 59:
			v = lo>>shift | hi<<(64-shift)
		default:
			v = lo >> shift
		}
		sb.WriteByte(crockford[v&31])
	}
	return sb.String()
}

// MustJSON marshals v and panics on error (only for types that cannot fail).
func MustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// Truncate shortens s to at most n runes, adding "…" when cut.
func Truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// SecretAllowed reports whether a bot may use a secret: the bot allows it
// (secretIds null = all) and the secret allows the bot (botIds null = all).
func SecretAllowed(s Secret, b Bot) bool {
	if b.SecretIDs != nil && !slices.Contains(b.SecretIDs, s.ID) {
		return false
	}
	if s.BotIDs != nil && !slices.Contains(s.BotIDs, b.ID) {
		return false
	}
	return true
}

// ConnectionAttached reports whether a bot may use a connection: the bot
// lists it, or the connection is for all bots (botIds null) or lists the bot.
func ConnectionAttached(c Connection, b Bot) bool {
	if slices.Contains(b.ConnectionIDs, c.ID) || c.BotIDs == nil {
		return true
	}
	return slices.Contains(c.BotIDs, b.ID)
}

// SizeText says how large a file is. It counts in thousands as the apps do, so
// that a person reads the same number everywhere.
func SizeText(n int64) string {
	switch {
	case n >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%d KB", (n+500)/1e3)
	}
	return fmt.Sprintf("%d bytes", n)
}
