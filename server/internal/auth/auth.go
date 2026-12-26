// Package auth makes and checks tokens: device tokens (stored only as
// hashes), bot tokens (derived with HMAC, so they are never stored), and
// pairing codes.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// The random source of crypto/rand never fails: Go ends the program instead.

// NewDeviceToken returns a new device token and its hash.
func NewDeviceToken() (token, hash string) {
	b := make([]byte, 32)
	rand.Read(b)
	token = "acd_" + base64.RawURLEncoding.EncodeToString(b)
	return token, HashToken(token)
}

// HashToken is the stored form of a device token.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// NewPairingCode returns 6 random digits.
func NewPairingCode() string {
	n, _ := rand.Int(rand.Reader, big.NewInt(1_000_000))
	return fmt.Sprintf("%06d", n.Int64())
}

// NewKey returns 32 random bytes, hex encoded (for the bot token key).
func NewKey() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// GenSource returns a bot's current token generation (rotating it revokes
// old tokens), or store.ErrNotFound. Implemented by the store.
type GenSource interface {
	BotTokenGen(ctx context.Context, botID string) (int64, error)
}

// BotTokens derives and verifies bot tokens: acb_<botID>_<gen>_<session>_<mac>.
// A token belongs to one session of the bot (its chat, a group, a task, …;
// its text in hex). So the server knows which session calls, and need
// not believe what the call says: a bot that was fooled in one session cannot
// act as another one.
type BotTokens struct {
	key  []byte
	gens GenSource
}

// NewBotTokens returns a token maker with a secret key.
func NewBotTokens(key []byte, gens GenSource) *BotTokens { return &BotTokens{key: key, gens: gens} }

// ErrBadToken is returned for an unknown or revoked token.
var ErrBadToken = errors.New("invalid bot token")

func (t *BotTokens) mac(botID string, gen int64, session string) string {
	m := hmac.New(sha256.New, t.key)
	m.Write([]byte(botID + "|" + strconv.FormatInt(gen, 10) + "|" + session))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// Token returns the current token of a bot's chat.
func (t *BotTokens) Token(ctx context.Context, botID string) (string, error) {
	return t.For(ctx, domain.ChatSession(botID))
}

// For returns the current token of a session of a bot.
func (t *BotTokens) For(ctx context.Context, s domain.Session) (string, error) {
	gen, err := t.gens.BotTokenGen(ctx, s.BotID)
	if err != nil {
		return "", err
	}
	session := s.String()
	return "acb_" + s.BotID + "_" + strconv.FormatInt(gen, 10) + "_" + hex.EncodeToString([]byte(session)) + "_" + t.mac(s.BotID, gen, session), nil
}

// Verify returns the bot id of a valid token.
func (t *BotTokens) Verify(ctx context.Context, token string) (string, error) {
	s, err := t.Session(ctx, token)
	return s.BotID, err
}

// Session returns the session of a valid token. An error other than
// ErrBadToken is a fault of the server and says nothing about the token.
func (t *BotTokens) Session(ctx context.Context, token string) (domain.Session, error) {
	var none domain.Session
	rest, ok := strings.CutPrefix(token, "acb_")
	if !ok {
		return none, ErrBadToken
	}
	parts := strings.SplitN(rest, "_", 4)
	if len(parts) != 4 {
		return none, ErrBadToken
	}
	botID := parts[0]
	gen, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return none, ErrBadToken
	}
	cur, err := t.gens.BotTokenGen(ctx, botID)
	if errors.Is(err, store.ErrNotFound) {
		return none, ErrBadToken
	}
	if err != nil {
		return none, err
	}
	if cur != gen {
		return none, ErrBadToken
	}
	key, err := hex.DecodeString(parts[2])
	if err != nil {
		return none, ErrBadToken
	}
	if !hmac.Equal([]byte(parts[3]), []byte(t.mac(botID, gen, string(key)))) {
		return none, ErrBadToken
	}
	return domain.ParseSession(string(key)), nil
}

type ctxKey int

const (
	botKey ctxKey = iota
	deviceKey
)

// WithBot stores an authenticated bot id in ctx.
func WithBot(ctx context.Context, botID string) context.Context {
	return context.WithValue(ctx, botKey, botID)
}

// BotFrom returns the authenticated bot id ("" if none).
func BotFrom(ctx context.Context) string {
	s, _ := ctx.Value(botKey).(string)
	return s
}

// WithDevice stores an authenticated device id in ctx.
func WithDevice(ctx context.Context, deviceID string) context.Context {
	return context.WithValue(ctx, deviceKey, deviceID)
}

// DeviceFrom returns the authenticated device id ("" if none).
func DeviceFrom(ctx context.Context) string {
	s, _ := ctx.Value(deviceKey).(string)
	return s
}
