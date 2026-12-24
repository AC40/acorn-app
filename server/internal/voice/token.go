package voice

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"time"
)

// Grant is what a LiveKit access token allows.
type Grant struct {
	Identity string
	Name     string
	Room     string
	// Attributes are set on the participant when it joins.
	Attributes map[string]string
	// AgentName and AgentMetadata dispatch an agent to the room when the
	// participant joins (explicit dispatch through the token).
	AgentName     string
	AgentMetadata string
	TTL           time.Duration
}

type videoGrant struct {
	RoomJoin       bool   `json:"roomJoin"`
	Room           string `json:"room"`
	CanPublish     bool   `json:"canPublish"`
	CanSubscribe   bool   `json:"canSubscribe"`
	CanPublishData bool   `json:"canPublishData"`
}

type agentDispatch struct {
	AgentName string `json:"agentName"`
	Metadata  string `json:"metadata,omitempty"`
}

type roomConfig struct {
	Agents []agentDispatch `json:"agents,omitempty"`
}

type claims struct {
	Iss        string            `json:"iss"`
	Sub        string            `json:"sub"`
	Nbf        int64             `json:"nbf"`
	Exp        int64             `json:"exp"`
	Name       string            `json:"name,omitempty"`
	Video      videoGrant        `json:"video"`
	Attributes map[string]string `json:"attributes,omitempty"`
	RoomConfig *roomConfig       `json:"roomConfig,omitempty"`
}

// Token signs a LiveKit access token (a JWT with HS256) with the API key
// and secret of the LiveKit server.
func Token(apiKey, apiSecret string, g Grant) (string, error) {
	if g.TTL <= 0 {
		g.TTL = 10 * time.Minute
	}
	now := time.Now()
	c := claims{Iss: apiKey, Sub: g.Identity, Name: g.Name, Nbf: now.Add(-10 * time.Second).Unix(), Exp: now.Add(g.TTL).Unix(),
		Video:      videoGrant{RoomJoin: true, Room: g.Room, CanPublish: true, CanSubscribe: true, CanPublishData: true},
		Attributes: g.Attributes}
	if g.AgentName != "" {
		c.RoomConfig = &roomConfig{Agents: []agentDispatch{{AgentName: g.AgentName, Metadata: g.AgentMetadata}}}
	}
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	body, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	unsigned := header + "." + base64.RawURLEncoding.EncodeToString(body)
	mac := hmac.New(sha256.New, []byte(apiSecret))
	mac.Write([]byte(unsigned))
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}
