package domain

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestWhoMayUseASecret(t *testing.T) {
	for _, c := range []struct {
		name       string
		ofBot, own []string // the secrets of the bot, the bots of the secret; nil = all
		want       bool
	}{
		{"open on both sides", nil, nil, true},
		{"the bot lists it", []string{"s"}, nil, true},
		{"the bot lists another", []string{"x"}, nil, false},
		{"the bot has none", []string{}, nil, false},
		{"the secret lists the bot", nil, []string{"b"}, true},
		{"the secret lists another", nil, []string{"x"}, false},
		{"the secret is for nobody", nil, []string{}, false},
		{"both list each other", []string{"s"}, []string{"b"}, true},
		{"only the bot says yes", []string{"s"}, []string{"x"}, false},
		{"only the secret says yes", []string{"x"}, []string{"b"}, false},
	} {
		if got := SecretAllowed(Secret{ID: "s", BotIDs: c.own}, Bot{ID: "b", SecretIDs: c.ofBot}); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestWhoMayUseAConnection(t *testing.T) {
	for _, c := range []struct {
		name       string
		ofBot, own []string // the connections of the bot, the bots of the connection; own nil = all
		want       bool
	}{
		{"for all bots", nil, nil, true},
		{"for nobody", nil, []string{}, false},
		{"the bot lists it", []string{"c"}, []string{}, true},
		{"the bot lists another", []string{"x"}, []string{}, false},
		{"the connection lists the bot", nil, []string{"b"}, true},
		{"the connection lists another", nil, []string{"x"}, false},
	} {
		in := ConnectionInput{BotIDs: c.own}
		if got := ConnectionAttached(Connection{ID: "c", ConnectionInput: in}, Bot{ID: "b", ConnectionIDs: c.ofBot}); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestIDsRise(t *testing.T) {
	ids := make([]string, 5000) // many of them in one millisecond
	for i := range ids {
		ids[i] = NewID()
	}
	for i, id := range ids {
		if len(id) != 26 {
			t.Fatalf("%q has %d characters", id, len(id))
		}
		if i > 0 && id <= ids[i-1] {
			t.Fatalf("%q comes after %q", id, ids[i-1])
		}
	}
}

func TestIDText(t *testing.T) {
	var all [16]byte
	for i := range all {
		all[i] = 0xff
	}
	for want, b := range map[string][16]byte{
		"00000000000000000000000000": {},
		"7ZZZZZZZZZZZZZZZZZZZZZZZZZ": all,
		// The example of the ULID specification.
		"01ARZ3NDEKTSV4RRFFQ69G5FAV": {0x01, 0x56, 0x3e, 0x3a, 0xb5, 0xd3, 0xd6, 0x76, 0x4c, 0x61, 0xef, 0xb9, 0x93, 0x02, 0xbd, 0x5b},
	} {
		if got := encodeBase32(b); got != want {
			t.Errorf("%x: %s, want %s", b, got, want)
		}
	}
}

func TestOptionalTellsMissingFromNull(t *testing.T) {
	for in, want := range map[string]Optional[[]string]{
		`{}`:               {},
		`{"botIds": null}`: {Set: true, Null: true},
		`{"botIds":[]}`:    {Set: true, Value: []string{}},
		`{"botIds":["b"]}`: {Set: true, Value: []string{"b"}},
	} {
		var got SecretInput
		if err := json.Unmarshal([]byte(in), &got); err != nil {
			t.Fatal(err)
		}
		if o := got.BotIDs; o.Set != want.Set || o.Null != want.Null || (o.Value == nil) != (want.Value == nil) || !slices.Equal(o.Value, want.Value) {
			t.Errorf("%s: %+v", in, o)
		}
	}
	var got SecretInput
	if json.Unmarshal([]byte(`{"botIds":"b"}`), &got) == nil {
		t.Error("a text passed for a list")
	}
}
