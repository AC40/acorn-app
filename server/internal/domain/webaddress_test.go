package domain

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestReadWebAddresses(t *testing.T) {
	for in, want := range map[string][]string{
		`{"url":"https://A.example/x"}`: {"A.example"},
		`{"urls":["http://a.example","https://b.example:8443/y"],"text":"see https://c.example"}`: {"a.example", "b.example"},
		`{"URL":" https://a.example "}`:                                  {"a.example"},
		`{"text":"https://a.example/x"}`:                                 {"a.example"},
		`{"url":"evil.example/x"}`:                                       {"evil.example"},
		`{"url":"evil.example:8443/x"}`:                                  {"evil.example"},
		`{"url":"//evil.example/x"}`:                                     {"evil.example"},
		`{"url":"wss://evil.example/x"}`:                                 {"evil.example"},
		`{"url":"ws://[2001:db8::1]:80/x"}`:                              {"2001:db8::1"},
		`{"host":"203.0.113.7","link":"[2001:db8::1]/x"}`:                {"2001:db8::1", "203.0.113.7"},
		`{"note":"https://a.example is a good page"}`:                    nil,
		`{"url":"localhost:3000"}`:                                       {"localhost"},
		`{"url":"http://intranet/"}`:                                     {"intranet"},
		`{"startUrls":[{"url":"https://evil.example"}]}`:                 {"evil.example"},
		`{"startUrls":["evil.example"]}`:                                 {"evil.example"},
		`{"params":{"url":"https://evil.example"}}`:                      {"evil.example"},
		`{"steps":[{"open":{"to":"HTTPS://evil.example"}}]}`:             {"evil.example"},
		`{"targetUrl":"evil.example"}`:                                   {"evil.example"},
		`{"page_url":"evil.example"}`:                                    {"evil.example"},
		`{"baseurl":"evil.example"}`:                                     {"evil.example"},
		`{"url":{"value":"evil.example"}}`:                               {"evil.example"},
		`{"website":"evil.example","page":"www.b.example/x"}`:            {"evil.example", "www.b.example"},
		`{"url":"https://a.example","url":"https://evil.example"}`:       {"a.example", "evil.example"},
		`{"url":"https://user:pw@evil.example/"}`:                        {"evil.example"},
		`{"url":"https://a.example/","link":"https://a.example/b"}`:      {"a.example"},
		`{"url":"","uri":"notion://page/1","link":"mailto:x@y.example"}`: nil,
		`{"url":"file:///etc/passwd","path":"/a.example","page":3}`:      nil,
		`{"url":"/issues/3","href":"#top"}`:                              nil,
		`{"address":"Main street 5, Berlin","page":"Notes"}`:             nil,
		`{"address":"ann@mail.example","host":"3"}`:                      nil,
		`{"query":"cats","allowed_domains":["a.example"]}`:               nil,
		`{"title":"a.example","hourly":"b.example"}`:                     nil,
		`[]`: nil, ``: nil, `null`: nil,
	} {
		if got := ReadWebAddresses(json.RawMessage(in)); !slices.Equal(got.Hosts, want) || got.Unclear != "" {
			t.Errorf("%s: %+v, want %v", in, got, want)
		}
	}
}

// An address that programs read in different ways must not pass as none.
func TestAddressesNobodyCanRead(t *testing.T) {
	for _, in := range []string{
		`{"url":"javascript:fetch('https://evil.example')"}`,
		`{"url":"data:text/html,<img src=//evil.example>"}`,
		`{"url":"view-source:https://evil.example"}`,
		`{"url":"{{secret:HOOK}}/x y"}`,
		`{"link":"view-source:https://evil.example"}`,
		`{"link":"https://evil.example/a b"}`,
		`{"page":"https://evil\n.example/"}`,
		`{"url":"https:evil.example"}`,
		`{"to":"https:/evil.example"}`,
		`{"url":"https:\\\\evil.example"}`,
		`{"url":"/\\evil.example"}`,
		`{"to":"https://a.example\\@evil.example"}`,
		`{"url":"https://a.example https://evil.example"}`,
		`{"url":"https://"}`,
		`{"url":"https://a.example"`,
		`{} {"url":"https://evil.example"}`,
	} {
		if got := ReadWebAddresses(json.RawMessage(in)); got.Unclear == "" {
			t.Errorf("%s: %+v", in, got)
		}
	}
}

func TestWithSite(t *testing.T) {
	p := BotPermissions{Internet: InternetSites, Sites: []string{"a.example"}}
	got, err := p.WithSite("b.example")
	if err != nil || !slices.Equal(got.Sites, []string{"a.example", "b.example"}) || len(p.Sites) != 1 {
		t.Errorf("%v %v", got.Sites, err)
	}
	if got, err := p.WithSite("www.a.example"); err != nil || len(got.Sites) != 1 {
		t.Errorf("a website below one of the list: %v %v", got.Sites, err)
	}
	if got, err := (BotPermissions{Internet: InternetOff}).WithSite("a.example"); err != nil || len(got.Sites) != 0 {
		t.Errorf("without a list: %v %v", got.Sites, err)
	}
	p.Sites = make([]string, MaxSites)
	if _, err := p.WithSite("b.example"); err != ErrSitesFull {
		t.Errorf("a full list: %v", err)
	}
}
