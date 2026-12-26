package domain

import (
	"slices"
	"testing"
)

func TestCleanSite(t *testing.T) {
	for in, want := range map[string]string{
		"example.com": "example.com", " Example.COM. ": "example.com", "https://docs.example.com/a?b#c": "docs.example.com",
		"*.example.com": "example.com", "example.com:8443": "example.com", "bücher.de": "xn--bcher-kva.de", "github.io": "github.io",
		"": "", "com": "", "co.uk": "", "localhost": "", "10.0.0.1": "", "127.1": "", "0x7f.1": "", "[::1]": "", "https://": "", "a b.com": "", "*": "", "*.com": "",
	} {
		got, err := CleanSite(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
}

func TestPermissionsOver(t *testing.T) {
	sites := BotPermissions{Network: true, Internet: InternetSites, Sites: []string{"example.com"}}
	off := BotPermissions{Internet: InternetOff, Sites: []string{"example.com"}}
	for _, c := range []struct {
		what     string
		new, old BotPermissions
		want     InternetMode
		network  bool
	}{
		{"an app without the choice changes the shell", BotPermissions{Shell: true, Network: true}, sites, InternetSites, true},
		{"the same when it is off", BotPermissions{Shell: true}, off, InternetOff, false},
		{"it turns the internet off", BotPermissions{}, sites, InternetOff, false},
		{"it turns the internet on", BotPermissions{Network: true}, off, InternetAll, true},
		{"a bot from before stays as it is", BotPermissions{}, BotPermissions{Network: true}, "", false},
		{"the choice decides about network", BotPermissions{Network: true, Internet: InternetOff}, BotPermissions{}, InternetOff, false},
		{"and the other way", BotPermissions{Internet: InternetAll}, BotPermissions{}, InternetAll, true},
	} {
		got, err := c.new.Over(c.old)
		if err != nil || got.Internet != c.want || got.Network != c.network {
			t.Errorf("%s: %+v %v", c.what, got, err)
		}
		if c.new.Internet == "" && !slices.Equal(got.Sites, c.old.Sites) {
			t.Errorf("%s: the list is %v", c.what, got.Sites)
		}
	}
	if _, err := (BotPermissions{Internet: "some"}).Over(sites); err == nil {
		t.Error("an unknown choice passed")
	}
	if _, err := (BotPermissions{Internet: InternetSites, Sites: []string{"com"}}).Over(sites); err == nil {
		t.Error("a whole ending passed")
	}
	got, _ := BotPermissions{Internet: InternetSites, Sites: []string{"https://a.example/x", "a.example"}}.Over(sites)
	if !slices.Equal(got.Sites, []string{"a.example"}) {
		t.Error(got.Sites)
	}
}

// A bot cannot make another one that reaches more than itself.
func TestPermissionsWithin(t *testing.T) {
	list := func(s ...string) BotPermissions {
		return BotPermissions{Network: true, Internet: InternetSites, Sites: s}
	}
	all, old, off := BotPermissions{Network: true, Internet: InternetAll}, BotPermissions{Network: true}, BotPermissions{Internet: InternetOff}
	for _, c := range []struct {
		what       string
		want, most BotPermissions
		internet   InternetMode
		network    bool
		sites      []string
	}{
		{"nothing said", old, list("a.example"), InternetSites, true, []string{"a.example"}},
		{"all", all, list("a.example"), InternetSites, true, []string{"a.example"}},
		{"another list", list("b.example", "x.a.example"), list("a.example"), InternetSites, true, []string{"x.a.example"}},
		{"a wider list", list("a.example"), list("x.a.example"), InternetSites, true, nil},
		{"from off", all, off, InternetOff, false, nil},
		{"to off", off, all, InternetOff, false, nil},
		{"off for an old switch", BotPermissions{}, list("a.example"), InternetOff, false, nil},
		{"both from before", old, BotPermissions{}, "", false, nil},
		{"a list below an old switch that is off", list("a.example"), BotPermissions{}, InternetOff, false, nil},
	} {
		got := c.want.Within(c.most)
		if got.Internet != c.internet || got.Network != c.network || c.sites != nil && !slices.Equal(got.Sites, c.sites) {
			t.Errorf("%s: %+v", c.what, got)
		}
	}
}
