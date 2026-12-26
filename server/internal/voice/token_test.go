package voice

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// LiveKit refuses a token with a wrong signature or a time that is over.
func TestToken(t *testing.T) {
	before := time.Now()
	tok, err := Token("key", "secret", Grant{Identity: "user-1", Room: "r", TTL: 10 * time.Minute, AgentName: AgentName, AgentMetadata: `{"sessionId":"x"}`})
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d parts", len(parts))
	}
	mac := hmac.New(sha256.New, []byte("secret"))
	mac.Write([]byte(parts[0] + "." + parts[1]))
	if parts[2] != base64.RawURLEncoding.EncodeToString(mac.Sum(nil)) {
		t.Fatal("the signature is wrong")
	}
	decode := func(part string, v any) {
		t.Helper()
		if err := json.Unmarshal(decode64(t, part), v); err != nil {
			t.Fatal(err)
		}
	}
	var head struct{ Alg, Typ string }
	decode(parts[0], &head)
	if head.Alg != "HS256" || head.Typ != "JWT" {
		t.Fatalf("header %+v", head)
	}
	var c struct {
		Iss, Sub string
		Nbf, Exp int64
		Video    struct {
			RoomJoin bool
			Room     string
		}
		RoomConfig struct {
			Agents []struct{ AgentName, Metadata string }
		}
	}
	decode(parts[1], &c)
	if c.Iss != "key" || c.Sub != "user-1" || !c.Video.RoomJoin || c.Video.Room != "r" ||
		len(c.RoomConfig.Agents) != 1 || c.RoomConfig.Agents[0].AgentName != AgentName || c.RoomConfig.Agents[0].Metadata != `{"sessionId":"x"}` {
		t.Fatalf("claims %+v", c)
	}
	if strings.Contains(string(decode64(t, parts[1])), "secret") {
		t.Fatal("the secret is in the token")
	}
	if c.Nbf > before.Unix() {
		t.Fatalf("not valid yet: %d", c.Nbf)
	}
	if left := c.Exp - before.Unix(); left < 600 || left > 605 {
		t.Fatalf("valid for %d s, want 600", left)
	}
}

func decode64(t *testing.T, part string) []byte {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
