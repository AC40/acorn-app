package botfile_test

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"acorn/internal/botfile"
	"acorn/internal/domain"
	"acorn/internal/usertz"
)

var served sync.Map

var web = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
	body, ok := served.Load(r.URL.String())
	out := &http.Response{StatusCode: 200, Header: http.Header{}, Request: r, Body: io.NopCloser(strings.NewReader(""))}
	if !ok {
		out.StatusCode = 404
		return out, nil
	}
	out.Body = io.NopCloser(strings.NewReader(body.(string)))
	return out, nil
})}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAHermesAgentBecomesABot(t *testing.T) {
	t.Parallel()
	f := setup(t)
	if err := usertz.Set(t.Context(), f.app.Store, "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	in, err := f.Offer(t.Context(), botfile.HermesExport(t))
	if err != nil {
		t.Fatal(err)
	}
	if in.Source.Kind != botfile.SourceHermes || in.Source.Author != "Ada" || in.Name != "research-bot" || in.Brain != nil || in.ApprovalPreset != domain.PresetBalanced {
		t.Errorf("%+v", in)
	}
	if want := []string{"The user reads papers on Mondays.", "The lab is in Oldtown.", "Prefers short answers."}; !slices.Equal(in.Memories, want) {
		t.Errorf("memories: %q", in.Memories)
	}
	if !in.Permissions.Shell || in.Permissions.Internet != domain.InternetAll || len(in.Secrets) != 2 || in.Secrets[0].ID != nil || len(in.Connections) != 2 {
		t.Errorf("what it asks for: %+v %+v %+v", in.Permissions, in.Secrets, in.Connections)
	}
	if len(in.Routines) != 2 || !strings.Contains(in.Routines[0].When, "08:00") || in.Routines[0].Problem != "" || in.Routines[1].Problem != "" {
		t.Errorf("routines: %+v", in.Routines)
	}
	if in.Skills == nil || len(in.Skills.Skills) != 1 || in.Skills.Skills[0].Name != "arxiv" {
		t.Errorf("skills: %+v", in.Skills)
	}

	b, err := f.Install(t.Context(), in.ID, botfile.Install{Brain: brain, Memories: true, Routines: true, Skills: []string{"arxiv"}})
	if err != nil {
		t.Fatal(err)
	}
	if b.Permissions.Shell || b.Permissions.Internet != domain.InternetOff || b.SecretIDs == nil || len(b.SecretIDs) != 0 || b.ApprovalPreset != domain.PresetBalanced {
		t.Errorf("it has what nobody turned on: %+v", b)
	}
	known, err := f.app.Memory.Folder(t.Context(), b.ID)
	if err != nil || len(known.Files) != 1 || known.Files[0].Path != "/memories/notes.md" || !strings.HasPrefix(known.Files[0].Content, "# Notes\n\n- ") || strings.Count(known.Files[0].Content, "\n- ") != 3 {
		t.Fatalf("memory of the bot: %+v %v", known, err)
	}
	list, err := f.app.Store.Routines(t.Context(), b.ID)
	if err != nil || len(list) != 2 {
		t.Fatalf("routines of the bot: %+v %v", list, err)
	}
	for _, r := range list {
		if r.Enabled {
			t.Errorf("a routine of a stranger runs: %+v", r)
		}
	}
	if all, _ := f.app.Skills.List(t.Context()); len(all) != 1 || all[0].Name != "arxiv" {
		t.Errorf("skills here: %+v", all)
	}
}

func TestMemoriesComeOnlyWithAYes(t *testing.T) {
	t.Parallel()
	f := setup(t)
	in, err := f.OfferText(t.Context(), `{"name": "Atlas", "role": "Plans trips", "memories": ["Likes window seats", "Likes window seats", "The key is sk-fake-fake-fake-fake-fake"],
		"instructions": "Be brief.", "routines": [{"name": "Fares", "prompt": "Check the fares.", "cron": "0 7 * * *"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if in.Source.Kind != botfile.SourceAnswer || !slices.Equal(in.Memories, []string{"Likes window seats"}) || !strings.Contains(strings.Join(in.Notes, " "), "1 thing it knew looks like a password or a key, and is left out.") {
		t.Errorf("%+v", in)
	}
	if in.Permissions.Shell || in.Permissions.Network || in.Skills != nil || len(in.Routines) != 1 {
		t.Errorf("it asks for nothing: %+v", in)
	}
	b, err := f.Install(t.Context(), in.ID, botfile.Install{Brain: brain})
	if err != nil {
		t.Fatal(err)
	}
	if known, err := f.app.Memory.Folder(t.Context(), b.ID); err != nil || len(known.Files) != 0 {
		t.Errorf("memories without a yes: %+v %v", known, err)
	}
	if list, err := f.app.Store.Routines(t.Context(), b.ID); err != nil || len(list) != 0 {
		t.Errorf("routines without a yes: %+v %v", list, err)
	}

	for name, text := range map[string]string{"no bot": "Hello, I am a bot.", "too long": strings.Repeat("x", 3<<20)} {
		if _, err := f.OfferText(t.Context(), text); !errors.Is(err, botfile.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestABotIsReadFromAnAddress(t *testing.T) {
	t.Parallel()
	f := setup(t)
	served.Store("https://grok.com/marketplace/bots/desk-owl", botfile.GrokTestPage)
	served.Store("https://codeload.github.com/ada/desk-helper/tar.gz/HEAD", string(botfile.Targz(t, "desk-helper-main/SOUL.md", "Be kind.")))
	served.Store("https://codeload.github.com/ada/many/tar.gz/v2", string(botfile.Targz(t, "many-v2/agents/desk/SOUL.md", "Be exact.", "many-v2/SOUL.md", "The wrong one.")))

	in, err := f.OfferLink(t.Context(), " grok.com/marketplace/bots/desk-owl?utm=1 ")
	if err != nil {
		t.Fatal(err)
	}
	if in.Source != (botfile.Source{Kind: botfile.SourceGrok, URL: "https://grok.com/marketplace/bots/desk-owl", Author: "Mira Stone"}) || in.Name != "Desk Owl" || len(in.Memories) != 3 {
		t.Errorf("%+v", in)
	}
	if len(in.Routines) != 2 || !strings.Contains(in.Routines[0].When, "07:30") || in.Routines[1].Problem != "" {
		t.Errorf("routines: %+v", in.Routines)
	}
	if in.Avatar.Shape != "house" || !slices.Equal(in.Avatar.Colors, []string{"#1CC3B0", "#088E7F", "#A0E6DE"}) {
		t.Errorf("look: %+v", in.Avatar)
	}
	if len(in.Connections) != 1 || in.Connections[0].Name != "Tracker" || in.Connections[0].ID != nil || !in.Connections[0].Asked {
		t.Errorf("apps: %+v", in.Connections)
	}

	served.Store("https://grok.com/product/bot/Ab3_xY-9kQ", botfile.GrokSharePage)
	for _, link := range []string{"x.ai/bot/Ab3_xY-9kQ", "https://grok.com/product/bot/Ab3_xY-9kQ?ref=x"} {
		in, err = f.OfferLink(t.Context(), link)
		if err != nil || in.Name != "Lantern" || in.Source != (botfile.Source{Kind: botfile.SourceGrok, URL: "https://grok.com/product/bot/Ab3_xY-9kQ", Author: "Mira Stone"}) {
			t.Errorf("%s: %+v %v", link, in, err)
		}
	}

	in, err = f.OfferLink(t.Context(), "https://github.com/ada/desk-helper")
	if err != nil || in.Name != "desk-helper" || in.Instructions != "Be kind." || in.Source.URL != "https://github.com/ada/desk-helper" || in.Source.Kind != botfile.SourceHermes {
		t.Errorf("a repository: %+v %v", in, err)
	}
	in, err = f.OfferLink(t.Context(), "https://github.com/ada/many/tree/v2/agents/desk")
	if err != nil || in.Instructions != "Be exact." || in.Source.URL != "https://github.com/ada/many/tree/v2/agents/desk" {
		t.Errorf("a folder of a repository: %+v %v", in, err)
	}

	for name, tc := range map[string][2]string{
		"another site":         {"https://example.com/bots/atlas", "ask the bot itself"},
		"no bot page":          {"https://grok.com/pricing", "grok.com/marketplace/bots/"},
		"a bot that is gone":   {"https://grok.com/marketplace/bots/gone", "has no bot at this address"},
		"a shared bot, gone":   {"https://x.ai/bot/gone-gone", "no shared bot"},
		"another page of x.ai": {"https://x.ai/news", "x.ai/bot/"},
		"no repository":        {"https://github.com/ada/nothing", "no public repository"},
		"a page of GitHub":     {"https://github.com/ada/desk-helper/issues/3", "github.com/name/agent"},
		"without https":        {"http://grok.com/marketplace/bots/desk-owl", "https://"},
		"with a sign-in in it": {"https://me:pw@grok.com/marketplace/bots/desk-owl", "not valid"},
		"nothing":              {"  ", "no address"},
	} {
		if _, err := f.OfferLink(t.Context(), tc[0]); !errors.Is(err, botfile.ErrInvalid) || !strings.Contains(err.Error(), tc[1]) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestABranchOfAHermesRepositoryMayHaveSlashes(t *testing.T) {
	t.Parallel()
	f := setup(t)
	archive := func(ref string, pairs ...string) {
		served.Store("https://codeload.github.com/ada/branches/tar.gz/"+ref, string(botfile.Targz(t, pairs...)))
	}
	archive("feature%2Fx", "branches-feature-x/SOUL.md", "At the top.", "branches-feature-x/agents/desk/SOUL.md", "In the folder.")
	archive("a%2Fb%2Fc", "branches-a-b-c/SOUL.md", "Three parts.")
	archive("v2", "branches-v2/SOUL.md", "The tag.", "branches-v2/agents/desk/SOUL.md", "The folder of the tag.")
	archive("v2%2Fnext", "branches-v2-next/SOUL.md", "Beside a tag.")
	archive("1%2F2%2F3%2F4%2F5%2F6%2F7%2F8%2F9", "branches/SOUL.md", "Too many parts.")

	for path, want := range map[string]string{
		"feature/x":             "At the top.",
		"feature%2Fx":           "At the top.",
		"feature/x/agents/desk": "In the folder.",
		"a/b/c":                 "Three parts.",
		"v2":                    "The tag.",
		"v2/agents/desk":        "The folder of the tag.",
		"v2/next":               "Beside a tag.",
	} {
		link := "https://github.com/ada/branches/tree/" + path
		in, err := f.OfferLink(t.Context(), link)
		if err != nil || in.Instructions != want || in.Name != "branches" || in.Source.URL != strings.ReplaceAll(link, "%2F", "/") {
			t.Errorf("%s: %q %q %+v %v", path, in.Name, in.Instructions, in.Source, err)
		}
	}
	for path, want := range map[string]string{
		"feature/y":           "no public repository or branch",
		"feature/x/agents/no": "no SOUL.md",
		"v2/agents/no":        "no SOUL.md",
		"feature/../v2":       "github.com/name/agent",
		"1/2/3/4/5/6/7/8/9":   "no public repository or branch",
	} {
		if _, err := f.OfferLink(t.Context(), "https://github.com/ada/branches/tree/"+path); !errors.Is(err, botfile.ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestABotFileNamesItsSource(t *testing.T) {
	t.Parallel()
	f := setup(t)
	in := f.offer(t, "")
	if in.Source.Kind != botfile.SourceAcorn || in.Memories == nil || len(in.Memories) != 0 {
		t.Errorf("%+v %v", in.Source, in.Memories)
	}
	if _, err := f.Offer(t.Context(), []byte("only words")); !errors.Is(err, botfile.ErrInvalid) || !strings.Contains(err.Error(), "not a bot file") {
		t.Errorf("words: %v", err)
	}
	if in, err := f.Offer(t.Context(), []byte(`{"name": "Pip", "role": "Helps"}`)); err != nil || in.Source.Kind != botfile.SourceAnswer {
		t.Errorf("an answer in a file: %+v %v", in.Source, err)
	}
}
