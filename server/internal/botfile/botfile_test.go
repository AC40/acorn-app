package botfile

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/skills"
)

var fakeKey = "sk-" + strings.Repeat("a1", 12)

func TestInspectFindsPrivateThings(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ kind, text, want string }{
		{KindSecret, "Use " + fakeKey + " for it.", "Use [secret] for it."},
		{KindSecret, "The password is hunter2!", "The password is [secret]"},
		{KindSecret, "PIN: 4711", "PIN: [secret]"},
		{KindSecret, "Das Passwort lautet Sommer2026", "Das Passwort lautet [secret]"},
		{KindSecret, "clone https://anna:s3cr3tpw@git.example.com/x", "clone https://anna:[secret]@git.example.com/x"},
		{KindSecret, "watch https://example.com/feed?token=abcdef123 daily", "watch https://example.com/feed?token=[secret] daily"},
		{KindSecret, "id 9f86d081884c7d659a2feaa0c55ad015", "id [secret]"},
		{KindMail, "Write to anna.müller@example.com, please.", "Write to [mail address], please."},
		{KindPhone, "Call +49 170 1234567 first.", "Call [phone number] first."},
		{KindPhone, "Call 0151 / 23456789", "Call [phone number]"},
		{KindAddress, "I live at Lindenstraße 12a, Berlin.", "I live at [address], Berlin."},
		{KindAddress, "Home: Am Alter Weg 3.", "Home: [address]."},
		{KindAddress, "Send it to 221 Baker Street, London.", "Send it to [address], London."},
		{KindServer, "ssh pi@192.168.1.20 and look", "ssh pi@[server address] and look"},
		{KindServer, "Open http://box.tail1234.ts.net:7777/x", "Open http://[server address]/x"},
	} {
		got, hits := inspect(c.text, privateRules)
		if got != c.want || len(hits) != 1 || hits[0].kind != c.kind {
			t.Errorf("%q → %q %+v", c.text, got, hits)
		}
	}
}

func TestInspectLeavesOrdinaryTextAlone(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"The password is stored in the vault. Use {{secret:GITHUB_TOKEN}}.",
		"Token: $GITHUB_TOKEN, never print it.",
		"Runs at 08:30 on 2026-12-25 and 2027-01-04, 1,000,000 times.",
		"Read https://github.com/anna/skills/tree/main/skills/trip-planner first.",
		"Mention @anna and use version 1.2.3.",
		"Unterwegs 3 Fragen stellen. Drive 20 miles.",
		"the-quick-brown-fox-jumps-over-the-lazy-dog-1234",
	} {
		if got, hits := inspect(text, privateRules); len(hits) > 0 {
			t.Errorf("%q → %q %+v", text, got, hits)
		}
	}
}

func TestShownNeverHasASecret(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"hunter2", "4711", fakeKey, "-----BEGIN PRIVATE" + " KEY-----\nabc"} {
		if got := (hit{KindSecret, s}).shown(); strings.Contains(got, s) || len(got) > 16 {
			t.Errorf("%q", got)
		}
	}
}

func TestVisible(t *testing.T) {
	t.Parallel()
	got, hidden := visible("Be kind.\u200b\U000E0053\U000E0045\u202e\r\nEnd 👩‍💻")
	if got != "Be kind.\nEnd 👩‍💻" || !hidden {
		t.Fatalf("%q %v", got, hidden)
	}
	for _, c := range []struct{ in, want string }{
		{"Hi 😀\U000E0100\U000E0148", "Hi 😀"},
		{"Hi 😀\ufe0f\ufe0f\ufe0e", "Hi 😀\ufe0f"},
		{"a\ufe0fb\ufe00", "ab"},
		{"x\u034f\u3164\u115f\u1160\uffa0y", "xy"},
		{"a\u200cb\u200dc 1\ufe0f", "abc 1"},
		{"a\u2800b\U000F0001", "ab"},
		{"نمی\u200c\u200d\u200cخواهم", "نمی\u200cخواهم"},
	} {
		if got, hidden := visible(c.in); got != c.want || !hidden {
			t.Errorf("%q: %q %v", c.in, got, hidden)
		}
	}
	for _, plain := range []string{"❤\ufe0f\u200d🔥 1\ufe0f⃣ ©\ufe0f ℹ\ufe0f", "نمی\u200cخواهم"} {
		if got, hidden := visible(plain); got != plain || hidden {
			t.Errorf("%q: %q", plain, got)
		}
	}
	if _, hidden := visible("Plain\ttext\r\nmore\u2028"); hidden {
		t.Fatal("line ends count as hidden")
	}
}

func file(t *testing.T, files ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i < len(files); i += 2 {
		w, err := z.Create(files[i])
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(files[i+1]))
	}
	_ = z.Close()
	return b.Bytes()
}

func TestDecodeRefusesWhatIsNoBot(t *testing.T) {
	t.Parallel()
	const ok = `{"format":"acornbot","version":1,"bot":{"name":"A"}`
	skill := "---\nname: x\ndescription: d\n---\n"
	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"no zip":        {[]byte("hello"), "not a bot file"},
		"other zip":     {file(t, "a.txt", "x"), "not a bot file"},
		"other format":  {file(t, manifestName, `{"format":"x","version":1}`), "not a bot file"},
		"newer":         {file(t, manifestName, `{"format":"acornbot","version":2}`), "newer Acorn"},
		"page path":     {file(t, manifestName, ok+`,"pages":[{"name":"../x"}]}`), "not valid"},
		"page missing":  {file(t, manifestName, ok+`,"pages":[{"name":"x"}]}`), "missing"},
		"huge page":     {file(t, manifestName, ok+`,"pages":[{"name":"x"}]}`, "pages/x.md", strings.Repeat("a", 600<<10)), "too large"},
		"huge manifest": {file(t, manifestName, strings.Repeat(" ", maxManifest+1)), "too large"},
		"skill path":    {file(t, manifestName, ok+"}", "skills/x/SKILL.md", skill, "skills/x/../../../../etc/cron.d/x", "x"), "outside"},
		"many":          {file(t, manifestName, ok+`,"secrets":[`+strings.Repeat(`"a",`, 200)+`"a"]}`), "too much"},
	} {
		if _, err := decode(t.Context(), c.data); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	c, err := decode(t.Context(), file(t, manifestName, ok+"}", manifestName, `{"format":"acornbot","version":1,"bot":{"name":"B"}}`))
	if err != nil || c.Bot.Name != "A" {
		t.Fatalf("%v %+v", err, c.Bot)
	}
}

func TestEncodeKeepsFilesAndModes(t *testing.T) {
	t.Parallel()
	b, err := skills.NewBundle([]skills.File{{Path: "SKILL.md", Data: []byte("---\nname: x\ndescription: d\n---\n")}, {Path: "bin/run", Data: []byte("#!/bin/sh\n"), Executable: true}})
	if err != nil {
		t.Fatal(err)
	}
	in := contents{skills: []skills.Bundle{b}, texts: map[string]string{"plan": "<p>Hi</p>"}}
	in.Bot.Name, in.Pages = "A", []pageHeader{{Name: "plan", Title: "Plan", Format: "html"}}
	data, err := encode(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := decode(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if out.texts["plan"] != "<p>Hi</p>" || len(out.found.Skills) != 1 {
		t.Fatalf("%+v", out)
	}
	files := out.found.Skills[0].Files
	if i := slices.IndexFunc(files, func(f skills.File) bool { return f.Path == "bin/run" }); i < 0 || !files[i].Executable {
		t.Fatalf("%+v", files)
	}
}

func TestWebsitesInAFile(t *testing.T) {
	list := domain.BotPermissions{Shell: true, Network: true, Internet: domain.InternetSites, Sites: []string{"example.com", "nas.fritz.box"}}
	for _, x := range []struct {
		in   domain.BotPermissions
		all  bool
		want domain.BotPermissions
	}{
		{list, false, domain.BotPermissions{Shell: true, Network: true, Internet: domain.InternetSites, Sites: []string{"example.com"}}},
		{list, true, list},
		{domain.BotPermissions{Network: true, Internet: domain.InternetSites}, false, domain.BotPermissions{Network: true, Internet: domain.InternetSites}},
		{domain.BotPermissions{Network: true}, false, domain.BotPermissions{Network: true, Internet: domain.InternetAll}},
		{domain.BotPermissions{Internet: domain.InternetOff}, false, domain.BotPermissions{Internet: domain.InternetOff}},
	} {
		raw, err := json.Marshal(exportPermissions(x.in, x.all))
		if err != nil {
			t.Fatal(err)
		}
		var p permissions
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		if got, err := offerPermissions(p); err != nil || !reflect.DeepEqual(got, x.want) {
			t.Errorf("%+v became %+v (%v)", x.in, got, err)
		}
	}
	if _, err := offerPermissions(permissions{Network: true, Sites: []string{"com"}}); err == nil {
		t.Error("a whole ending is no website")
	}
}

func TestABotFileOfVersionOneKeepsItsForm(t *testing.T) {
	t.Parallel()
	const stored = `{"format":"acornbot","version":1,"bot":{"name":"A","role":"Helper","instructions":"Help.",` +
		`"avatar":{"emoji":"x","colors":["#fff"],"seed":7,"shape":"own","figure":{"name":"Fox","tiles":[{"x":1,"y":2,"angle":45,"flip":true}],"order":["a"],"eyes":[{"tile":"a","x":1,"y":2}],"eyeSize":3,` +
		`"talk":[{"tile":"a","x":1,"y":2,"turn":3,"speed":4}],"life":[{"tile":"a","x":1,"y":2,"turn":3}]},"picture":"cA=="},` +
		`"brain":{"kind":"acp","agentId":"claude","provider":"p","model":"m","options":{"effort":"high"}},"approvals":"balanced",` +
		`"permissions":{"manageBots":true,"useComputer":true,"shell":true,"network":true,"messageBots":true,"sites":["example.com"]}},` +
		`"routines":[{"name":"R","prompt":"Go","triggers":[{"type":"schedule","schedule":{"type":"cron","cron":"0 8 * * *","timezone":"UTC"}},` +
		`{"type":"watch","watch":{"kind":"url","url":"https://example.com","selector":"h1","contains":"x","command":"c","path":"p","everySeconds":60}}],` +
		`"notify":"always","missed":"skip","beside":true,"maxRuns":2,"remember":true}],` +
		`"connections":["C"],"secrets":["S"],"pages":[{"name":"plan","title":"Plan","format":"html"}]}`
	c, err := decode(t.Context(), file(t, manifestName, stored, "pages/plan.html", "<p>Hi</p>"))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(domain.MustJSON(c.manifest)); got != stored || c.texts["plan"] != "<p>Hi</p>" {
		t.Errorf("%s\nwant\n%s", got, stored)
	}
}
