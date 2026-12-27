package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/addresses"
	"acorn/internal/api"
	"acorn/internal/app"
	"acorn/internal/apple"
	"acorn/internal/approvals"
	"acorn/internal/appsources"
	"acorn/internal/backup"
	"acorn/internal/botfile"
	"acorn/internal/botlimits"
	"acorn/internal/calendars"
	"acorn/internal/channels"
	"acorn/internal/computer"
	"acorn/internal/doctor"
	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/events"
	"acorn/internal/files"
	"acorn/internal/linkpreview"
	"acorn/internal/mailaccounts"
	"acorn/internal/meetings"
	"acorn/internal/memory"
	"acorn/internal/ntfy"
	"acorn/internal/pages"
	"acorn/internal/routines"
	"acorn/internal/runtime"
	"acorn/internal/selfupdate"
	"acorn/internal/sites"
	"acorn/internal/skills"
	"acorn/internal/store"
	"acorn/internal/threads"
	"acorn/internal/usage"
	"acorn/internal/voice"
)

// The contract between the server and the apps. These tests write what the
// real API answers into apple/AcornKit/Tests/Contract; ContractTests.swift
// reads the same files with the types of the apps. After a change to an
// answer on purpose:
//
//	go test ./internal/api -run TestContract -update

var update = flag.Bool("update", false, "write the contract files anew")

const contractDir = "../../../apple/AcornKit/Tests/Contract"

// noSample are GET routes without a sample, and why.
var noSample = map[string]string{
	"GET /api/ws":                                   "the WebSocket: see events.json",
	"GET /api/files/content":                        "the bytes of a file",
	"GET /api/files/zip":                            "the bytes of a file",
	"GET /api/threads/{}/export":                    "the bytes of a file",
	"GET /api/uploads/{}":                           "the bytes of a file",
	"GET /api/link-previews/{}/icon":                "the bytes of a picture",
	"GET /api/meetings/{}/audio":                    "the bytes of a recording",
	"GET /api/meetings/{}/export":                   "the bytes of a file",
	"GET /api/internal/secrets":                     "for bots, not for apps",
	"GET /api/internal/voice/sessions/{}":           "for the voice worker",
	"GET /api/internal/voice/sessions/{}/asks/next": "for the voice worker",
	"GET /api/internal/voice/sessions/{}/openai/{}": "for the voice worker",
}

// choices are values for fields that take one of a few words. fill puts
// "Some text" into every other string.
var choices = map[string]any{
	"AgentInfo.Auth":       "ok",
	"ApprovalBecause.Kind": domain.BecausePreset, "ApprovalBecause.Preset": domain.PresetCareful,
	"ApprovalOption.ID": domain.DecisionAllowOnce, "ApprovalOption.Kind": domain.DecisionAllowOnce,
	"ApprovalRequest.Kind": "mcp", "ApprovalRequest.Risk": domain.RiskHigh, "ApprovalRequest.State": domain.ApprovalDenied,
	"ApprovalReview.Decision": domain.ReviewDeny, "ApprovalRule.Action": domain.ActionAllow, "ApprovalWarning.Kind": domain.WarnSends,
	"Author.Type": domain.AuthorBot, "Avatar.Shape": "pine", "Avatar.Picture": "/9j/2wAA", "AvatarEye.Tile": "a", "AvatarMove.Tile": "slant", "AvatarFigure.Order": "a",
	"AutoDecision.By": domain.ByReview, "AutoDecision.Decision": domain.ActionDeny, "AutoDecision.Kind": "mcp", "AutoDecision.Risk": domain.RiskHigh,
	"Balance.Currency": "USD", "Backup.Kind": "auto", "Job.Kind": "backup", "Outcome.Kind": "auto", "Settings.Every": backup.EveryDay, "Settings.Time": "03:30", "Disk.Level": "low",
	"Offsite.Kind": backup.PlaceSFTP, "Offsite.SignIn": backup.SignInKey, "OffsiteStatus.State": backup.OffsiteFailed, "Address.Kind": addresses.Tailscale,
	"Check.State": doctor.Warn, "Check.Page": doctor.PageCopies, "Progress.State": selfupdate.Running,
	"BotPermissions.Internet": domain.InternetSites, "State.Kind": botlimits.KindSystemd, "State.Can": "memory",
	"BotMessageData.Direction": "in", "BotStatus.State": domain.StateWorking, "BotStatus.Doing": domain.DoingWriting,
	"AnswerNow.State": domain.StateThinking, "AnswerNow.Doing": domain.DoingReading,
	"Brain.Kind": "acp", "Brain.AgentID": "claude-acp", "Brain.Provider": "", "BrainSource.Kind": "agent",
	"ChiefSettings.BriefAt": "08:00", "ChiefSettings.QuietFrom": "22:00", "ChiefSettings.QuietTo": "07:00",
	"Column.Type": domain.ColNumber, "CollectionChange.Kind": domain.ChangeUpdate, "CollectionChange.Via": "page",
	"CompactionData.Reason": "context_limit", "Connection.Status": "needs_auth", "Connection.Auth": "oauth",
	"ConnectionInput.Transport": "http", "ConnectionTemplate.Auth": "header",
	"ErrorData.Code": "agent_failed", "EventAccount.Source": "github", "EventConfig.Source": "github", "FavoriteModel.Kind": "acp", "GroupStatus.State": domain.StateWorking, "GroupStatus.Doing": domain.DoingReading,
	"Fallback.Mode": domain.FallbackOwn, "FallbackNow.Cause": domain.CauseLimit,
	"HandoffData.Mode": domain.HandoffSummary, "HandoffData.Cause": domain.CauseLimit, "InstructionAuthor.Kind": "bot",
	"Item.Status": domain.ItemDone, "Limits.Kind": "acp", "Limits.Status": "ok", "LoginFlow.State": domain.LoginWaitingUser,
	"MailAccount.Auth": domain.MailAuthPassword, "MailAccount.Sending": domain.MailSendingOn, "MailServer.Security": domain.MailTLS,
	"Meeting.Source": domain.MeetingBot, "Meeting.Platform": domain.PlatformMeet, "Meeting.State": domain.MeetingDone,
	"MeetingCardData.Source": domain.MeetingBot, "MeetingCardData.Platform": domain.PlatformMeet, "MeetingCardData.State": domain.MeetingDone,
	"Skill.Source": skills.SourceUser, "Upcoming.Platform": domain.PlatformMeet, "Upcoming.Plan": "send",
	"MeetingCardData.Notes": domain.PartReady, "MeetingNotes.State": domain.PartReady,
	"MeetingTranscript.State": domain.PartFinal, "MeetingTranscript.Source": domain.TranscriptScribe, "MeetingTranscript.Language": "en",
	"Memory.Kind": domain.MemoryFact, "Memory.Source": domain.SourceBot, "Mention.Kind": domain.MentionBot, "MessageSource.Kind": domain.SourceEmail,
	"Page.Format": domain.PageMarkdown, "Page.UpdatedBy": "bot", "PageCardData.Format": domain.PageMarkdown, "PageCardData.Action": "updated",
	"PageAction.Kind": "message", "PageActionRun.Kind": "message", "PageActionRun.State": domain.ActionDone,
	"PlanEntry.Status": "in_progress", "PlanEntry.Priority": "high", "ProviderInfo.Kind": "openai", "ProviderInfo.Purpose": "brain",
	"Reaction.Emoji": "👍", "Recovery.Cause": domain.CauseLimit, "Recovery.State": domain.RecoveryWaiting,
	"RoutineInput.Notify": domain.NotifyOnFindings, "RoutineNoticeData.Event": domain.NoticePaused,
	"RoutineOptions.Missed": domain.MissedTell, "RoutineProgress.EndedReason": domain.EndedRuns, "Routine.CreatedBy": "bot",
	"RoutineRun.Status": domain.RunOK, "RoutineRun.Trigger": domain.TriggerSchedule, "RoutineRunData.Trigger": domain.TriggerWatch,
	"RoutineSuggestionData.State": domain.SuggestionOpen, "RuleMatch.Kind": "mcp",
	"Schedule.Type": domain.ScheduleCron, "Schedule.Cron": "0 8 * * *", "Schedule.Timezone": "Europe/Berlin",
	"SignInData.State": domain.SignInWaiting, "Subagent.State": runtime.SubagentDone, "SubagentStep.Kind": "read", "SubagentStep.Status": "completed",
	"SystemData.Level": "warning", "Task.Kind": domain.TaskAgent, "Task.Report": domain.ReportAll, "Task.StartedBy": "bot", "Task.State": domain.TaskDone,
	"Task.StoppedBy": "user", "TasksData.StartedBy": "bot", "TemplateNeed.Kind": "secret",
	"Told.State": domain.ToldSent, "Told.Feedback": domain.FeedbackSooner, "ToolCallData.Kind": "edit", "ToolCallData.Status": "completed", "ToolCallData.Checked": "allowed",
	"File.Change": skills.FileChanged, "Finding.Kind": botfile.KindMail, "Import.ApprovalPreset": domain.PresetBalanced,
	"SharePage.Format": domain.PageMarkdown, "ImportPage.Format": domain.PageMarkdown, "ImportItem.Kind": domain.MemoryCore, "Trigger.Type": domain.TriggerSchedule, "Voice.Category": "premade", "WatchSource.Kind": domain.WatchURL, "Window.Kind": "session",
	"Bot.ApprovalPreset": domain.PresetBalanced, "Filter.Op": "contains", "Routine.LastStatus": domain.RunOK,
	"calendars.Status.State": calendars.StateSignIn, "channels.Status.State": channels.StateConnected, "mailaccounts.Status.State": mailaccounts.StateOK,
	"meetings.Settings.AutoJoinOnly": "with_others", "JoinerInfo.State": "ready", "CalendarSource.Kind": "feed", ".State": "ready", // of the transcriber
	"MeetingHit.Field": "transcript", "Learned.Change": "changed",
	"WorkItem.Owner": domain.WorkOfUser, "WorkItem.State": domain.WorkOpen, "WorkItem.ClaimState": domain.ClaimedDone, "WorkSource.By": domain.WorkByChat,
}

// A choice for a field that was renamed would be left out in silence.
func TestEachChoiceIsForAField(t *testing.T) {
	fields := map[string]bool{}
	for path, src := range goSources(t) {
		f, err := parser.ParseFile(token.NewFileSet(), path, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			if x, ok := spec.Type.(*ast.StructType); ok {
				for _, field := range x.Fields.List {
					for _, name := range field.Names {
						fields[spec.Name.Name+"."+name.Name], fields[f.Name.Name+"."+spec.Name.Name+"."+name.Name] = true, true
					}
				}
			}
			return true
		})
	}
	for name := range choices {
		if !strings.HasPrefix(name, ".") && !fields[name] {
			t.Errorf("no type of the server has the field %s", name)
		}
	}
}

var someTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// filled returns v with every empty field set, so that a sample shows all
// that an answer can hold, also fields that come later.
func filled[T any](v T) T {
	fill(reflect.ValueOf(&v).Elem(), "", "")
	return v
}

func fill(v reflect.Value, field, tag string) {
	name, _, _ := strings.Cut(tag, ",")
	switch x := v.Addr().Interface().(type) {
	case *time.Time:
		if x.IsZero() {
			*x = someTime
		}
		return
	case *json.RawMessage:
		if len(*x) == 0 {
			*x = json.RawMessage(`{"path":"/notes.md"}`)
		}
		return
	}
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			tag := f.Tag.Get("json")
			if !f.IsExported() || tag == "-" {
				continue
			}
			owner := v.Type().Name()
			if long := v.Type().String(); choices[long+"."+f.Name] != nil { // two packages have a type of that name
				owner = long
			}
			fill(v.Field(i), owner+"."+f.Name, tag)
		}
	case reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		fill(v.Elem(), field, tag)
	case reflect.Slice:
		if v.Len() == 0 {
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		}
		for i := range v.Len() {
			fill(v.Index(i), field, tag)
		}
	case reflect.Map:
		if v.Len() == 0 {
			e := reflect.New(v.Type().Elem()).Elem()
			fill(e, field, "")
			v.Set(reflect.MakeMap(v.Type()))
			v.SetMapIndex(reflect.ValueOf("key").Convert(v.Type().Key()), e)
		}
	case reflect.Interface:
		if v.IsNil() {
			v.Set(reflect.ValueOf("Some text"))
		}
	case reflect.String:
		word, known := choices[field]
		switch {
		case v.String() != "":
		case known:
			v.SetString(fmt.Sprint(word))
		case name == "id" || strings.HasSuffix(name, "Id") || strings.HasSuffix(name, "Ids"):
			v.SetString(domain.NewID())
		case name == "url" || strings.HasSuffix(name, "Url"):
			v.SetString("https://example.com/")
		case name == "colors":
			v.SetString("#AABBCC")
		default:
			v.SetString("Some text")
		}
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64:
		if v.Int() == 0 {
			v.SetInt(3)
		}
	case reflect.Float64:
		if v.Float() == 0 {
			v.SetFloat(1.5)
		}
	}
}

// --- form of the files ---

var (
	ulid      = regexp.MustCompile(`[0-9A-HJKMNP-TV-Z]{26}`)
	timestamp = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)$`)
	day       = regexp.MustCompile(`^\d{4}-\d\d-\d\d$`)
	hash      = regexp.MustCompile(`[0-9a-f]{32,}`)
	tempDir   = regexp.MustCompile(`^/\S*/TestContract\w*/\d+`)
	color     = regexp.MustCompile(`^#[0-9A-F]{6}$`)
	localURL  = regexp.MustCompile(`127\.0\.0\.1:\d+`)
	// Numbers and words of this machine and this moment.
	ofThisRun = map[string]any{"shape": "pine", "seed": 7, "token": "acd_token", "uptimeSeconds": 60, "hostname": "server", "os": "linux", "arch": "amd64", "dataDir": "/data", "version": "1.0.0",
		"durationMs": 1200, "eventSeq": 7, "ms": 12, "timezone": "Europe/Berlin"}
)

// sameKind tells the version of a program from the number of a page's version.
func sameKind(fixed, v any) bool {
	_, text := v.(string)
	_, number := v.(json.Number)
	_, want := fixed.(string)
	return text && want || number && !want
}

// plain gives an answer the same form in every run: ids are counted, times
// are one time, and sentences are "Some text", because the contract is about
// the form and not about the words.
func plain(v any, key string, ids map[string]string) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for _, k := range slices.Sorted(maps.Keys(x)) {
			name := plain(k, "", ids).(string)
			if fixed, ok := ofThisRun[k]; ok && sameKind(fixed, x[k]) {
				out[name] = fixed
				continue
			}
			out[name] = plain(x[k], k, ids)
		}
		if out["warnBelow"] != nil { // how full the disk of this machine is
			out["level"] = "ok"
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = plain(x[i], key, ids)
		}
		return out
	case json.Number:
		if f, _ := x.Float64(); f > 1000 { // sizes of this machine's disk
			return 1000
		}
	case string:
		if key == "picture" && x != "" { // the rules for ids below would break it
			return "/9j/2wAA"
		}
		if timestamp.MatchString(x) {
			return "2026-01-02T03:04:05.678Z"
		}
		if day.MatchString(x) {
			return "2026-01-02"
		}
		if ids[x] != "" {
			return ids[x]
		}
		x = tempDir.ReplaceAllString(x, "/data")
		x = ulid.ReplaceAllStringFunc(x, func(id string) string {
			if ids[id] == "" {
				ids[id] = fmt.Sprintf("ID%d", len(ids)+1)
			}
			return ids[id]
		})
		if color.MatchString(x) { // a new bot gets any
			return "#AABBCC"
		}
		x = localURL.ReplaceAllString(hash.ReplaceAllString(x, "HASH"), "127.0.0.1:7777")
		if strings.ContainsAny(x, " \n") {
			return "Some text"
		}
		return x
	}
	return v
}

func (c *contract) plain(raw []byte) any {
	c.t.Helper()
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		c.t.Fatalf("%v in %s", err, raw)
	}
	return plain(v, "", maps.Clone(c.names))
}

// compare holds v against the stored file, or writes it.
func compare(t *testing.T, name string, v any) {
	t.Helper()
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", " ")
	if err := e.Encode(v); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(contractDir, name)
	if *update {
		if err := os.MkdirAll(contractDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	old, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(old, b.Bytes()) {
		return
	}
	was, now := strings.Split(string(old), "\n"), strings.Split(b.String(), "\n")
	i := 0
	for i < len(was) && i < len(now) && was[i] == now[i] {
		i++
	}
	part := func(s []string) string { return strings.Join(s[max(0, i-3):min(len(s), i+4)], "\n") }
	t.Errorf("the server answers in another form than %s says (line %d).\nstored:\n%s\nnow:\n%s\n\nIf that is on purpose, run\n\tgo test ./internal/api -run TestContract -update\nand let ContractTests.swift read the new files.", name, i+1, part(was), part(now))
}

// --- the answers ---

type contract struct {
	*harness
	t       *testing.T
	ctx     context.Context
	answers map[string]any
	names   map[string]string // of short random ids, which nothing else tells from words
	sub     *events.Sub
}

// newContract starts the real API and engine, but none of the loops that
// watch the time or the network.
func newContract(t *testing.T, script fakeruntime.Script) *contract {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	fake := &fakeruntime.Factory{Kind: "acp", AgentID: "fake", Script: script}
	a, err := app.New(ctx, app.Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer(), Factories: []runtime.Factory{fake}})
	if err != nil {
		t.Fatal(err)
	}
	a.API.Agents, a.API.Connections, a.API.Providers = sampleAgents{}, sampleCatalog{}, sampleProviders{storeProviders{st: a.Store}}
	if err := a.Engine.Start(ctx); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a.API.Handler())
	t.Cleanup(func() {
		srv.Close()
		cancel()
		a.Engine.Stop()
		a.Close()
	})
	c := &contract{harness: &harness{t: t, app: a, srv: srv, fake: fake}, t: t, ctx: ctx, answers: map[string]any{}, names: map[string]string{}}
	c.sub, _, _, _ = a.Bus.Subscribe(0, 8192)
	code, _, err := api.NewPairingCode(ctx, a.Store, domain.RightsAll)
	c.must(err)
	var res struct {
		Token string `json:"token"`
	}
	c.answers["POST /api/pair"] = c.plain(c.do("POST", "/api/pair", map[string]any{"code": code, "deviceName": "Mac", "platform": "macos"}, 200, &res))
	c.token = res.Token
	return c
}

// sampleAgents stands for the installed agents.
type sampleAgents struct{ api.AgentService }

func (sampleAgents) List(context.Context) []domain.AgentInfo {
	return []domain.AgentInfo{filled(domain.AgentInfo{})}
}
func (sampleAgents) Models(context.Context, string) ([]domain.ModelInfo, error) {
	return []domain.ModelInfo{filled(domain.ModelInfo{})}, nil
}
func (sampleAgents) Login(string) (domain.LoginFlow, error) {
	return filled(domain.LoginFlow{}), nil
}

// sampleProviders lists one that is set up and one that is not.
type sampleProviders struct{ storeProviders }

func (sampleProviders) List(context.Context) ([]domain.ProviderInfo, error) {
	return []domain.ProviderInfo{filled(domain.ProviderInfo{}),
		{ID: "elevenlabs", Name: "ElevenLabs", Kind: domain.ProviderElevenLabs, Purpose: "voice", Models: []domain.ModelInfo{}}}, nil
}

type sampleCatalog struct{ api.ConnectionService }

func (sampleCatalog) Catalog(context.Context) ([]domain.ConnectionTemplate, error) {
	return []domain.ConnectionTemplate{filled(domain.ConnectionTemplate{})}, nil
}

func (c *contract) must(err error) {
	c.t.Helper()
	if err != nil {
		c.t.Fatal(err)
	}
}

// get asks the real API and keeps the answer under route.
func (c *contract) get(route, path string) {
	c.t.Helper()
	v := c.plain(c.do("GET", path, nil, 200, nil))
	if l, ok := v.([]any); ok && len(l) == 0 {
		c.t.Errorf("GET %s answers an empty list: seed something for it", path)
	}
	c.answers["GET "+route] = v
}

// sample keeps an answer that needs somebody else's server or Docker. v has the type
// that the handler writes.
func (c *contract) sample(route string, v any) {
	c.answers["GET "+route] = c.plain(domain.MustJSON(v))
}

// like keeps sample as the answer to route: it shows every field, and a real
// answer here has only some of them. raw is the real answer, so that a field
// with a new name shows.
func (c *contract) like(route string, raw []byte, sample any) {
	c.t.Helper()
	form := domain.MustJSON(sample)
	c.answers[route] = c.plain(form)
	real, want := c.plain(raw), c.plain(form)
	if l, ok := real.([]any); ok && len(l) == 0 {
		c.t.Errorf("%s answers an empty list: seed something for it", route)
	}
	// Fields that are always sent: all of an answer that a handler puts
	// together, and what an empty value of a type still has.
	always, isMap := want.(map[string]any)
	if v := reflect.ValueOf(sample); v.Kind() == reflect.Struct {
		always, isMap = c.plain(domain.MustJSON(reflect.Zero(v.Type()).Interface())).(map[string]any)
	}
	if got, ok := real.(map[string]any); ok && isMap {
		for k := range always {
			if _, sent := got[k]; !sent {
				c.t.Errorf("%s: the server does not send %q", route, k)
			}
		}
	}
	c.sameForm(route, real, want)
}

func (c *contract) getLike(route, path string, sample any) {
	c.t.Helper()
	c.like("GET "+route, c.do("GET", path, nil, 200, nil), sample)
}

// sameForm says where real has a field or a kind of value that want lacks.
func (c *contract) sameForm(at string, real, want any) {
	c.t.Helper()
	switch r := real.(type) {
	case nil:
	case map[string]any:
		w, ok := want.(map[string]any)
		if !ok {
			c.t.Errorf("%s is an object, not %v", at, want)
			return
		}
		for k, v := range r {
			field, known := w[k]
			if each, isMap := w["key"]; isMap && len(w) == 1 { // as fill writes a map
				field, known = each, true
			}
			if !known {
				c.t.Errorf("%s: the server sends %q, which the sample does not have", at, k)
				continue
			}
			c.sameForm(at+"."+k, v, field)
		}
	case []any:
		w, ok := want.([]any)
		if !ok || len(w) == 0 {
			c.t.Errorf("%s is a list, not %v", at, want)
			return
		}
		for _, x := range r {
			c.sameForm(at+"[]", x, w[0])
		}
	default:
		if want != nil && reflect.TypeOf(plainNumber(real)) != reflect.TypeOf(plainNumber(want)) {
			c.t.Errorf("%s is %v, not %v", at, real, want)
		}
	}
}

// plainNumber: plain makes an int of some numbers.
func plainNumber(v any) any {
	if n, ok := v.(int); ok {
		return json.Number(fmt.Sprint(n))
	}
	return v
}

// likeTheServer asks for what the server here can answer in part.
func (c *contract) likeTheServer(bot domain.Bot) {
	own := "/api/bots/" + bot.ID

	c.getLike("/api/memories/search", "/api/memories/search?q=text", map[string]any{"memories": []domain.Memory{filled(domain.Memory{})}, "hasMore": true})
	c.like("POST /api/memory-imports", c.do("POST", "/api/memory-imports", map[string]any{"text": "- Lives in Oldtown\n- My password is hunter2"}, 200, nil), filled(memory.ImportList{}))

	c.like("POST /api/files/folder", c.do("POST", "/api/files/folder?root=shared", map[string]any{"path": "/Plans"}, 201, nil), filled(domain.FileEntry{}))
	c.like("POST /api/files/move", c.do("POST", "/api/files/move?root=shared", map[string]any{"moves": []map[string]string{{"from": "/plan.md", "to": "/Plans/plan.md"}}}, 200, nil),
		map[string]any{"moved": []files.Move{filled(files.Move{})}})

	c.getLike("/api/skills/{}/file", "/api/skills/haiku/file?path=SKILL.md", filled(skills.FileText{}))
	var in struct{ ID string }
	c.like("POST /api/skill-imports", c.sendRaw("POST", "/api/skill-imports", "application/zip", skillZip(c.t, map[string]string{"haiku/SKILL.md": apiSkill}), 201, &in), filled(skills.Import{}))
	c.getLike("/api/skill-imports/{}/file", "/api/skill-imports/"+in.ID+"/file?skill=haiku&path=SKILL.md", filled(skills.FileText{}))

	c.getLike("/api/bots/{}/share", own+"/share", filled(botfile.Share{}))
	file := c.do("POST", own+"/share", map[string]any{"pages": []string{c.first("GET", "/api/pages")}}, 200, nil)
	c.like("POST /api/bot-imports", c.sendRaw("POST", "/api/bot-imports", "application/zip", file, 201, &in), filled(botfile.Import{Brain: &apiBrain}))
	c.getLike("/api/bot-imports/{}/page", "/api/bot-imports/"+in.ID+"/page?name=list", map[string]string{"text": "Some text"})

	c.getLike("/api/backups", "/api/backups", filled(backup.Overview{}))
	c.getLike("/api/doctor", "/api/doctor", map[string]any{"checks": []doctor.Check{filled(doctor.Check{})}})
	c.getLike("/api/update", "/api/update", filled(selfupdate.Status{}))
	c.app.API.PublicURL = "https://acorn.example.com"
	c.getLike("/api/addresses", "/api/addresses", map[string]any{"addresses": []addresses.Address{filled(addresses.Address{})}})
	c.getLike("/api/diagnostics", "/api/diagnostics", map[string]string{"text": "Some text"})
	c.getLike("/api/log", "/api/log", map[string]bool{"detailed": true})
	c.getLike("/api/bots/{}/internet", own+"/internet", filled(sites.State{Brain: []string{"api.anthropic.com"}}))
	c.getLike("/api/bot-limits", "/api/bot-limits", filled(botlimits.State{}))
	c.getLike("/api/channels/slack-manifest", "/api/channels/slack-manifest?botId="+bot.ID, filled(channels.SlackManifest{}))
	c.getLike("/api/calendars", "/api/calendars", filled(calendars.Overview{}))
	c.getLike("/api/ntfy", "/api/ntfy", filled(ntfy.View{}))
}

// allowed makes requests of a bot that the user has said yes to.
func (c *contract) allowed(bot domain.Bot, command string, n int) {
	for range n {
		c.must(c.app.Store.CreateApprovalRequest(c.ctx, domain.ApprovalRequest{ID: domain.NewID(), BotID: bot.ID, ThreadID: bot.ThreadID, Title: "Run", Kind: "execute", Preview: &command,
			Risk: domain.RiskLow, State: domain.ApprovalAllowed, DecidedBy: domain.Ptr("Mac"), CreatedAt: domain.Now(), Options: approvals.DefaultOptions()}))
	}
}

func TestContractAnswers(t *testing.T) {
	c := newContract(t, nil)
	st, ctx := c.app.Store, c.ctx
	bot := c.createBot("Ada", nil)
	c.until("the next millisecond", func() bool { return domain.Now().After(bot.CreatedAt) }) // the list goes by time
	other := c.createBot("Bob", nil)
	var group domain.Group
	c.do("POST", "/api/groups", map[string]any{"name": "Team", "memberIds": []string{bot.ID, other.ID}}, 201, &group)
	c.do("PATCH", "/api/bots/"+bot.ID, map[string]any{"instructions": "Be brief.", "avatar": filled(domain.Avatar{Emoji: domain.Ptr("🦊"), Figure: aFigure(t), Picture: aPicture(16, 16)}),
		"voice": map[string]any{"id": "voice1", "name": "Vera"}, "secretIds": []string{}, "fallback": map[string]any{"mode": "own", "brain": map[string]any{"kind": "acp", "agentId": "fake"}}}, 200, nil)
	c.must(st.SetSetting(ctx, "bot_commands:"+bot.ID, `{"harness":"acp:fake:","commands":[{"name":"compact","description":"Shorten","hint":"what to keep"}]}`))

	c.get("/api/info", "/api/info")
	c.do("PATCH", "/api/devices/me", map[string]any{"computer": filled(domain.ComputerCapabilities{})}, 200, nil)
	c.get("/api/devices", "/api/devices")
	c.get("/api/device-settings", "/api/device-settings")
	c.do("PATCH", "/api/features", map[string]any{"voice": false}, 200, nil)
	c.get("/api/features", "/api/features")
	c.do("PATCH", "/api/features", map[string]any{"voice": true}, 200, nil)
	c.get("/api/bot-templates", "/api/bot-templates")
	c.get("/api/bots/{}/instructions/history", "/api/bots/"+bot.ID+"/instructions/history")
	c.get("/api/bots/{}/commands", "/api/bots/"+bot.ID+"/commands")

	// Items of every kind, in a thread of their own order.
	samples := itemSamples()
	for _, kind := range slices.Sorted(maps.Keys(samples)) {
		it := domain.Item{ID: domain.NewID(), ThreadID: other.ThreadID, TurnID: domain.Ptr(domain.NewID()), Kind: kind, Status: domain.ItemDone, CreatedAt: someTime, UpdatedAt: someTime,
			Author: threads.BotAuthor(other), Text: domain.Ptr("Findings about squirrels"), Data: samples[kind], Reactions: []domain.Reaction{filled(domain.Reaction{})}}
		c.must(st.CreateItem(ctx, &it))
		c.get("/api/items/{} "+string(kind), "/api/items/"+it.ID)
	}
	c.answers["GET /api/items/{}"] = c.answers["GET /api/items/{} "+string(domain.KindUserMessage)]
	delete(c.answers, "GET /api/items/{} "+string(domain.KindUserMessage))
	c.get("/api/threads/{}/items", "/api/threads/"+other.ThreadID+"/items?limit=1")
	c.get("/api/search", "/api/search?q=squirrels&limit=1")

	c.must(st.CreateMemory(ctx, filled(domain.Memory{BotID: &bot.ID, SaidBy: "Anna"})))
	c.get("/api/bots/{}/memories", "/api/bots/"+bot.ID+"/memories")
	c.must(st.CreateMemory(ctx, filled(domain.Memory{BotID: &bot.ID, CreatedAt: time.Now(), UpdatedAt: time.Now()})))
	c.get("/api/memories/recent", "/api/memories/recent?botId="+bot.ID+"&days=7")
	c.get("/api/bots/{}/memory-reach", "/api/bots/"+bot.ID+"/memory-reach")

	c.must(st.CreateTasks(ctx, []domain.Task{filled(domain.Task{OwnerID: bot.ID, WorkerID: other.ID, GroupID: &group.ID})}))
	c.get("/api/tasks", "/api/tasks")
	c.get("/api/tasks/{}", "/api/tasks/"+c.first("GET", "/api/tasks"))
	c.full(other)

	c.seedRoutines(bot)
	c.seedApprovals(bot)
	c.seedPages(bot)
	c.seedMeetings(bot)
	c.seedChief(bot)

	c.must(st.CreateSecret(ctx, filled(domain.Secret{Name: "GITHUB_TOKEN", BotIDs: []string{bot.ID}}), "made-up-value"))
	c.get("/api/secrets", "/api/secrets")
	c.must(st.CreateConnection(ctx, filled(domain.Connection{ConnectionInput: domain.ConnectionInput{BotIDs: []string{bot.ID}}})))
	c.get("/api/connections", "/api/connections")
	c.get("/api/connection-catalog", "/api/connection-catalog")

	c.get("/api/agents", "/api/agents")
	c.get("/api/agents/{}/models", "/api/agents/claude-acp/models")
	c.get("/api/agent-settings", "/api/agent-settings")
	c.get("/api/login-flows/{}", "/api/login-flows/x")
	c.do("PUT", "/api/providers/openai", map[string]any{"apiKey": "made-up-key"}, 200, nil)
	c.get("/api/providers", "/api/providers")
	c.sample("/api/providers/{}/models", []domain.ModelInfo{filled(domain.ModelInfo{})})
	c.do("PUT", "/api/favorite-models", map[string]any{"kind": "acp", "agentId": "claude-acp", "model": "opus", "favorite": true}, 200, nil)
	c.do("PUT", "/api/favorite-models", map[string]any{"kind": "api", "provider": "openai", "model": "gpt-5", "favorite": true}, 200, nil)
	c.get("/api/brains", "/api/brains")

	c.must(st.InsertUsage(ctx, store.UsageRecord{ID: domain.NewID(), At: time.Now(), BotID: bot.ID, BotName: "Ada", TurnID: domain.NewID(), RoutineID: domain.NewID(), RoutineName: "News",
		Source: "turn", BrainKind: "api", Provider: "openai", Model: "gpt-5", InputTokens: 100, OutputTokens: 50, CacheReadTokens: 20, CacheWriteTokens: 10, CostUSD: domain.Ptr(0.5), CostSource: "estimate"}))
	c.must(st.InsertUsage(ctx, store.UsageRecord{ID: domain.NewID(), At: time.Now(), BotID: bot.ID, BotName: "Ada", TurnID: domain.NewID(),
		Source: "call", BrainKind: "api", Provider: "elevenlabs", Model: "scribe_v2_realtime", AudioSeconds: 90, Characters: 400, CostUSD: domain.Ptr(0.25), CostSource: "estimate"}))
	c.get("/api/usage", "/api/usage?range=today")
	c.do("PATCH", "/api/usage/spending", map[string]any{"limitUsd": 20}, 200, nil)
	c.do("PATCH", "/api/usage/spending", map[string]any{"botId": bot.ID, "limitUsd": 5, "useFallback": true}, 200, nil)
	c.get("/api/usage/spending", "/api/usage/spending")
	c.get("/api/usage/prices", "/api/usage/prices")
	c.app.API.Limits = usage.NewLimits(usage.LimitsDeps{Sources: func(context.Context) []usage.Source {
		return []usage.Source{{ID: "claude-acp", Name: "Claude", Kind: "acp", Read: func(context.Context) (usage.Limits, error) { return filled(usage.Limits{ID: "claude-acp"}), nil }}}
	}, OnChange: func([]usage.Limits) {}, MonthSpend: func(context.Context) map[string]float64 { return nil }})
	c.get("/api/usage/limits", "/api/usage/limits?refresh=1")

	c.do("PUT", "/api/files/content?root=shared&path=/plan.md", map[string]any{"text": "squirrels"}, 200, nil)
	c.get("/api/files", "/api/files?root=shared&path=/")
	c.get("/api/files/search", "/api/files/search?root=shared&path=/&q=squirrels&contents=true")
	c.get("/api/files/search all", "/api/files/search?root=all&q=plan")
	c.do("POST", "/api/skills", map[string]any{"content": apiSkill}, 201, nil)
	c.get("/api/skills", "/api/skills")
	c.get("/api/skills/{}", "/api/skills/haiku")
	c.sample("/api/skills/{} imported", filled(skills.Skill{}))

	c.do("PUT", "/api/chat-list/pins", map[string]any{"ids": []string{bot.ID}}, 200, nil)
	var list domain.ChatList
	c.do("POST", "/api/chat-list/sections", map[string]any{"name": "Work"}, 200, &list)
	c.do("PATCH", "/api/chat-list/chats/"+other.ID, map[string]any{"muted": true, "hidden": true, "sectionId": list.Sections[0].ID}, 200, nil)
	c.get("/api/chat-list", "/api/chat-list")
	c.must(st.CreateNotification(ctx, filled(domain.Notification{BotID: bot.ID, ReturnedAt: nil})))
	c.get("/api/notifications", "/api/notifications")

	c.withVoice("")
	c.get("/api/voice", "/api/voice")
	c.sample("/api/voice/voices", []voice.Voice{filled(voice.Voice{})})
	c.answers["POST /api/voice/print"] = c.plain(domain.MustJSON(filled(voice.PrintInfo{})))
	c.sample("/api/voice/server", filled(voice.ServerModels{}))
	c.answers["POST /api/voice/test"] = c.plain(domain.MustJSON(filled(voice.Trial{})))
	c.do("POST", "/api/voice/terms", map[string]any{"term": "Nguyen", "say": "Win", "heard": []string{"when"}}, 200, nil)
	c.get("/api/voice/terms", "/api/voice/terms")
	c.sample("/api/link-previews", filled(linkpreview.Preview{}))
	c.get("/api/link-previews/settings", "/api/link-previews/settings")
	c.sample("/api/channels", []channels.Channel{filled(channels.Channel{Kind: "telegram"}), filled(channels.Channel{Kind: "email"}), filled(channels.Channel{Kind: "slack"})})
	c.sample("/api/channels/{}", filled(channels.Channel{Kind: "telegram"}))
	c.get("/api/turn-settings", "/api/turn-settings")
	c.must(st.CreateSide(ctx, store.SideRecord{SideChat: domain.SideChat{ID: domain.NewID(), BotID: bot.ID, ThreadID: domain.NewID(), CreatedAt: someTime}}))
	c.get("/api/bots/{}/side", "/api/bots/"+bot.ID+"/side")

	c.get("/api/bots", "/api/bots")
	c.get("/api/bots/{}", "/api/bots/"+bot.ID)
	c.get("/api/groups", "/api/groups")
	c.get("/api/groups/{}", "/api/groups/"+group.ID)

	c.do("DELETE", "/api/bots/"+other.ID, nil, 204, nil)
	c.get("/api/deleted", "/api/deleted")
	c.get("/api/storage", "/api/storage")
	c.sample("/api/backups/offsite/files", []backup.Copy{filled(backup.Copy{Name: "acorn-20260102-030405-auto.acorn"})})

	c.likeTheServer(bot)

	for r := range serverRoutes(t) {
		_, have := c.answers[r]
		why := noSample[r]
		switch {
		case !strings.HasPrefix(r, "GET /api/"):
		case !have && why == "":
			t.Errorf("%s has no sample: ask for it here, or say in noSample why not", r)
		case have && why != "":
			t.Errorf("%s has a sample and stands in noSample", r)
		}
	}
	compare(t, "answers.json", c.answers)
	compare(t, "words.json", domainWords(t))
}

// full keeps answers with the parts that the real ones here do not have.
func (c *contract) full(bot domain.Bot) {
	c.sample("/api/tasks/{} full", struct {
		domain.Task
		Usage map[string]any `json:"usage"`
	}{filled(domain.Task{}), map[string]any{"inputTokens": 100, "outputTokens": 50, "costUsd": 0.5}})
	c.sample("/api/memories/recent full", []memory.Learned{filled(memory.Learned{})})
	c.sample("/api/meetings?q= full", map[string]any{"hits": []domain.MeetingHit{filled(domain.MeetingHit{})}, "more": true})
	c.sample("/api/search full", map[string]any{"hits": []domain.SearchHit{filled(domain.SearchHit{Kind: domain.KindUserMessage, Author: threads.BotAuthor(bot)})}, "hasMore": true})
	c.sample("/api/pages/{}/data full", map[string]any{"collections": []domain.Collection{}, "actions": []domain.PageAction{filled(domain.PageAction{})}, "problem": "Some text"})
	c.sample("/api/decisions/{} full", filled(domain.AutoDecision{}))
}

// first returns the id of the first thing in a list.
func (c *contract) first(method, path string) string {
	c.t.Helper()
	var l []struct {
		ID string `json:"id"`
	}
	c.do(method, path, nil, 200, &l)
	if len(l) == 0 {
		c.t.Fatalf("%s is empty", path)
	}
	return l[0].ID
}

var apiBrain = domain.Brain{Kind: "api", Provider: "openai", Model: "gpt-5"}

func itemSamples() map[domain.ItemKind]json.RawMessage {
	j := func(v any) json.RawMessage { return domain.MustJSON(v) }
	return map[domain.ItemKind]json.RawMessage{
		domain.KindUserMessage:       j(filled(domain.UserMessageData{})),
		domain.KindAssistantMessage:  j(filled(domain.CallLineData{})),
		domain.KindThinking:          nil,
		domain.KindToolCall:          j(filled(domain.ToolCallData{})),
		domain.KindApproval:          j(filled(domain.ApprovalRequest{})),
		domain.KindPlan:              j(filled(domain.PlanData{})),
		domain.KindBotMessage:        j(filled(domain.BotMessageData{})),
		domain.KindRoutineRun:        j(filled(domain.RoutineRunData{})),
		domain.KindHandoff:           j(filled(domain.HandoffData{ToBrain: apiBrain})),
		domain.KindCompaction:        j(filled(domain.CompactionData{})),
		domain.KindSystem:            j(filled(domain.SystemData{})),
		domain.KindError:             j(filled(domain.ErrorData{})),
		domain.KindTurnSummary:       j(filled(domain.TurnSummaryData{})),
		domain.KindFiles:             j(filled(domain.FilesData{})),
		domain.KindPage:              j(filled(domain.PageCardData{})),
		domain.KindSignIn:            j(filled(domain.SignInData{})),
		domain.KindRoutineNotice:     j(filled(domain.RoutineNoticeData{})),
		domain.KindRoutineSuggestion: j(filled(domain.RoutineSuggestionData{})),
		domain.KindTasks:             j(filled(domain.TasksData{})),
		domain.KindTaskResults:       j(filled(domain.TaskResultsData{})),
		domain.KindMeeting:           j(filled(domain.MeetingCardData{})),
	}
}

func sampleTriggers() []domain.Trigger {
	kinds := []domain.TriggerType{domain.TriggerSchedule, domain.TriggerWebhook, domain.TriggerWatch, domain.TriggerEvent}
	out := make([]domain.Trigger, len(kinds))
	for i, k := range kinds {
		x := filled(domain.Trigger{Type: k})
		s, w, a, e := x.Schedule, x.Webhook, x.Watch, x.Event
		x.Schedule, x.Webhook, x.Watch, x.Event = nil, nil, nil, nil
		switch k {
		case domain.TriggerSchedule:
			x.Schedule = s
		case domain.TriggerWebhook:
			x.Webhook = w
		case domain.TriggerWatch:
			x.Watch = a
		default:
			x.Event = e
		}
		out[i] = x
	}
	return out
}

func (c *contract) seedRoutines(bot domain.Bot) {
	st, ctx := c.app.Store, c.ctx
	r := filled(domain.Routine{RoutineInput: domain.RoutineInput{BotID: bot.ID, Triggers: sampleTriggers()}})
	c.must(st.CreateRoutine(ctx, r))
	c.must(st.SaveRoutineTriggers(ctx, r.ID, r.Triggers, someTime))
	c.must(st.SetTriggerKey(ctx, r.Triggers[1].ID, "made-up-key", "…key"))
	c.must(st.CreateRoutineRun(ctx, filled(domain.RoutineRun{RoutineID: r.ID, ItemID: nil, ItemSeq: nil})))
	c.must(st.AddRoutineReport(ctx, filled(domain.RoutineReport{RoutineID: r.ID})))
	c.must(st.SaveEventAccount(ctx, filled(domain.EventAccount{}), "made-up-token"))
	c.get("/api/routines", "/api/routines")
	c.getLike("/api/routines/week", "/api/routines/week", filled(routines.Week{}))
	c.get("/api/routines/{}/runs", "/api/routines/"+r.ID+"/runs")
	c.get("/api/routines/{}/reports", "/api/routines/"+r.ID+"/reports")
	c.get("/api/routines/{}/triggers/{}/key", "/api/routines/"+r.ID+"/triggers/"+r.Triggers[1].ID+"/key")
	c.get("/api/event-sources", "/api/event-sources")
	c.sample("/api/event-accounts/{}/options", filled(appsources.Options{}))
}

func (c *contract) seedApprovals(bot domain.Bot) {
	st, ctx := c.app.Store, c.ctx
	rule := filled(domain.ApprovalRule{BotID: &bot.ID, EndedAt: domain.Ptr(time.Now())}) // one that ended long ago is gone
	c.must(st.CreateRule(ctx, rule))
	ar := filled(domain.ApprovalRequest{BotID: bot.ID, ThreadID: bot.ThreadID, State: domain.ApprovalPending, RuleID: &rule.ID, ExpiresAt: domain.Ptr(time.Now().Add(time.Hour))})
	c.must(st.CreateApprovalRequest(ctx, ar))
	d := filled(domain.AutoDecision{BotID: bot.ID, ThreadID: bot.ThreadID, RuleID: &rule.ID, MadeRule: &rule.ID, RequestID: &ar.ID})
	c.must(st.AddAutoDecision(ctx, d))
	c.do("PATCH", "/api/safety", map[string]any{"brain": map[string]any{"kind": "acp", "agentId": "fake"}}, 200, nil)
	c.get("/api/approvals", "/api/approvals?state=pending")
	c.get("/api/approval-rules", "/api/approval-rules?ended=1")
	c.do("PATCH", "/api/bots/"+bot.ID, map[string]any{"approvalPreset": domain.PresetCareful}, 200, nil)
	c.allowed(bot, "ls notes", 5)
	c.getLike("/api/rule-suggestions", "/api/rule-suggestions", []domain.RuleSuggestion{filled(domain.RuleSuggestion{Match: domain.RuleMatch{Kind: "mcp"}})})
	c.do("PATCH", "/api/bots/"+bot.ID, map[string]any{"approvalPreset": domain.PresetBalanced}, 200, nil)
	c.get("/api/approval-settings", "/api/approval-settings")
	c.get("/api/safety", "/api/safety")
	c.get("/api/decisions", "/api/decisions?limit=1")
	c.get("/api/decisions/{}", "/api/decisions/"+d.ID)
}

func (c *contract) seedPages(bot domain.Bot) {
	p, _, err := c.app.Pages.Write(c.ctx, pages.WriteInput{BotID: bot.ID, Name: "list", Title: "List", Content: "```acorn\nbutton: Ask\nmessage: Hello there\n```"})
	c.must(err)
	who := pages.Actor{Author: threads.BotAuthor(bot), Via: "page"}
	_, err = c.app.Pages.CreateCollection(c.ctx, p, pages.NewCollection{Name: "firms", Columns: []pages.ColumnInput{{Name: "Name"}, {Name: "Value", Type: "number", Unit: "€"}, {Name: "State", Type: "choice", Options: []domain.OptionInput{{Name: "Open"}}}},
		Rows: []map[string]any{{"Name": "ACME", "Value": 10.0}}}, who)
	c.must(err)
	col, rows, err := c.app.Store.CollectionRows(c.ctx, p.ID, "firms")
	c.must(err)
	c.names[rows[0].ID] = "row1"
	for i, x := range col.Columns {
		c.names[x.ID] = fmt.Sprintf("column%d", i+1)
		for j, o := range x.Options {
			c.names[o.ID] = fmt.Sprintf("option%d", j+1)
		}
	}
	_, err = c.app.Pages.UpdateRows(c.ctx, p.ID, "firms", []pages.RowEdit{{ID: rows[0].ID, Version: 1, Cells: map[string]any{"Value": 20.0}}}, who)
	c.must(err)
	base := "/api/pages/" + p.ID
	c.get("/api/pages", "/api/pages")
	c.get("/api/pages/{}", base)
	_, _, err = c.app.Pages.Write(c.ctx, pages.WriteInput{BotID: bot.ID, Name: "list", Title: "List", Content: "Another text."})
	c.must(err)
	c.do("POST", base+"/restore", map[string]any{"version": 1}, 200, nil)
	c.get("/api/pages/{}/versions", base+"/versions")
	c.get("/api/pages/{}/versions/{}", base+"/versions/1")
	c.get("/api/pages/{}/data", base+"/data")
	c.get("/api/pages/{}/data/{}", base+"/data/firms")
	c.get("/api/pages/{}/data/{}/changes", base+"/data/firms/changes")
}

func (c *contract) seedMeetings(bot domain.Bot) {
	st, ctx := c.app.Store, c.ctx
	m := filled(domain.Meeting{BotID: bot.ID, Title: "Squirrels"})
	c.must(st.CreateMeeting(ctx, store.MeetingRecord{Meeting: m, Rev: 1}))
	_, err := st.PutSegments(ctx, m.ID, []domain.MeetingSegment{filled(domain.MeetingSegment{SpeakerID: m.Speakers[0].ID, Key: "1"})}, false)
	c.must(err)
	c.get("/api/meetings", "/api/meetings")
	c.answers["GET /api/meetings?q="] = c.plain(c.do("GET", "/api/meetings?q=squirrels", nil, 200, nil))
	c.get("/api/meetings/{}", "/api/meetings/"+m.ID)
	c.get("/api/meetings/{}/transcript", "/api/meetings/"+m.ID+"/transcript")
	// The rest depends on Docker and calendars.
	c.sample("/api/meetings/setup", filled(meetings.Setup{Joiner: joiner}))
	c.sample("/api/meetings/upcoming", map[string]any{"events": []meetings.Upcoming{filled(meetings.Upcoming{})}, "sources": []meetings.CalendarSource{filled(meetings.CalendarSource{})}})
	c.sample("/api/meetings/{}/audio/{}", map[string]any{"received": 3})
}

var joiner = meetings.JoinerInfo{Platforms: map[string]bool{"meet": true, "teams": true, "webex": true, "zoom": false}}

func (c *contract) seedChief(bot domain.Bot) {
	st, ctx := c.app.Store, c.ctx
	c.must(st.PutChief(ctx, filled(domain.ChiefSettings{BotID: bot.ID})))
	c.must(st.PutWork(ctx, filled(domain.WorkItem{BotID: bot.ID})))
	c.must(st.PutWork(ctx, filled(domain.WorkItem{BotID: bot.ID, State: domain.WorkDone, ClosedAt: domain.Ptr(time.Now())})))
	c.must(st.PutTold(ctx, filled(domain.Told{BotID: bot.ID, At: time.Now()})))
	c.must(st.AddLesson(ctx, filled(domain.Lesson{BotID: bot.ID, Kind: domain.FeedbackNote})))
	c.must(st.SaveMailAccount(ctx, filled(domain.MailAccount{BotIDs: []string{bot.ID}, Address: "ada@example.com"}), []byte(`{}`)))
	c.get("/api/chief/{}", "/api/chief/"+bot.ID)
	c.get("/api/chief/{}/work", "/api/chief/"+bot.ID+"/work")
	c.get("/api/chief/{}/told", "/api/chief/"+bot.ID+"/told")
	c.get("/api/mail", "/api/mail")
	c.app.Apple.HandleStatus(ctx, c.first("GET", "/api/devices"), domain.MustJSON(apple.Report{Awake: domain.Ptr(true), Kinds: map[string]apple.KindState{apple.Calendar: {On: true, Permission: apple.PermGranted}}}))
	c.must(c.app.Apple.SetGrants(ctx, bot.ID, []string{apple.Calendar}))
	c.get("/api/apple", "/api/apple")
}

// --- the events ---

func TestContractEvents(t *testing.T) {
	script := func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		h := r.Host()
		h.Emit(runtime.Commands{List: []runtime.Command{{Name: "compact", Description: "Shorten", Hint: domain.Ptr("what")}}})
		h.Emit(runtime.Context{Tokens: 100, Window: 1000})
		return fakeruntime.Echo(ctx, r, req)
	}
	c := newContract(t, script)
	ctx, st := c.ctx, c.app.Store
	bot := c.createBot("Ada", nil)
	var group domain.Group
	c.do("POST", "/api/groups", map[string]any{"name": "Team", "memberIds": []string{bot.ID, c.createBot("Bob", nil).ID}}, 201, &group)
	c.do("POST", "/api/threads/"+bot.ThreadID+"/messages", map[string]any{"text": "hi"}, 201, nil)
	c.waitItems(bot.ThreadID, hasKind(domain.KindTurnSummary, 1))
	c.do("POST", "/api/threads/"+group.ThreadID+"/messages", map[string]any{"text": "@ada hi"}, 201, nil)
	c.waitItems(group.ThreadID, hasKind(domain.KindTurnSummary, 1))
	c.do("POST", "/api/bots/"+bot.ID+"/side", map[string]any{"text": "aside"}, 201, nil)
	c.do("POST", "/api/skills", map[string]any{"content": apiSkill}, 201, nil)
	c.do("PUT", "/api/favorite-models", map[string]any{"kind": "acp", "agentId": "fake", "model": "m", "favorite": true}, 200, nil)
	c.do("PUT", "/api/chat-list/pins", map[string]any{"ids": []string{bot.ID}}, 200, nil)
	c.do("PATCH", "/api/features", map[string]any{"voice": false}, 200, nil)
	p, _, err := c.app.Pages.Write(ctx, pages.WriteInput{BotID: bot.ID, Name: "list", Title: "List", Content: "Nuts"})
	c.must(err)
	c.do("DELETE", "/api/pages/"+p.ID, nil, 204, nil)
	r := filled(domain.Routine{RoutineInput: domain.RoutineInput{BotID: bot.ID, Triggers: sampleTriggers()[:1]}})
	c.must(st.CreateRoutine(ctx, r))
	c.do("DELETE", "/api/routines/"+r.ID, nil, 204, nil)
	n := filled(domain.Notification{BotID: bot.ID})
	c.must(st.CreateNotification(ctx, n))
	c.do("DELETE", "/api/notifications/"+n.ID, nil, 204, nil)
	task := filled(domain.Task{OwnerID: bot.ID, WorkerID: bot.ID})
	c.must(st.CreateTasks(ctx, []domain.Task{task}))
	c.do("DELETE", "/api/tasks/"+task.ID, nil, 204, nil)
	m := filled(domain.Meeting{BotID: bot.ID})
	c.must(st.CreateMeeting(ctx, store.MeetingRecord{Meeting: m, Rev: 1}))
	c.do("DELETE", "/api/meetings/"+m.ID, nil, 204, nil)
	c.do("PUT", "/api/chief/"+bot.ID, map[string]any{"on": true, "workList": true}, 200, nil)
	c.app.Apple.HandleStatus(ctx, c.first("GET", "/api/devices"), domain.MustJSON(apple.Report{Kinds: map[string]apple.KindState{apple.Calendar: {On: true, Permission: apple.PermGranted}}}))
	c.do("DELETE", "/api/groups/"+group.ID, nil, 204, nil)
	c.do("DELETE", "/api/bots/"+bot.ID, nil, 204, nil)

	// What the real server sent: the first of each type.
	out := map[string]any{}
	put := func(typ string, data any) {
		out[typ] = c.plain(domain.MustJSON(map[string]any{"type": typ, "seq": 7, "data": data}))
	}
	c.sub.Close()
	for ev := range c.sub.C {
		if _, ok := out[ev.Type]; !ok {
			put(ev.Type, ev.Data)
		}
	}
	for _, typ := range []string{"bot.status", "bot.context", "bot.commands", "group.status", "item.delta", "turn.started", "turn.completed", "side.updated",
		"skills.changed", "favorite_models.updated", "features.updated", "bot.deleted", "group.deleted", "page.deleted", "routine.deleted", "notification.deleted",
		"task.deleted", "meeting.deleted", "chief.updated", "apple.updated", "deleted.changed", "chat_list.updated"} {
		if out[typ] == nil {
			t.Errorf("the server sent no %s", typ)
		}
	}

	// Things that the server sends as they are, with every field set.
	for typ, v := range map[string]any{
		"bot.updated": filled(domain.Bot{}), "group.updated": filled(domain.Group{}), "item.created": filled(domain.Item{Kind: domain.KindUserMessage, Data: domain.MustJSON(filled(domain.UserMessageData{}))}),
		"item.updated": filled(domain.Item{Kind: domain.KindToolCall, Data: domain.MustJSON(filled(domain.ToolCallData{}))}), "approval.requested": filled(domain.ApprovalRequest{State: domain.ApprovalPending}), "approval.resolved": filled(domain.ApprovalRequest{}),
		"routine.updated": filled(domain.Routine{RoutineInput: domain.RoutineInput{Triggers: sampleTriggers()}}), "routine.run": filled(domain.RoutineRun{}), "task.updated": filled(domain.Task{}),
		"notification": filled(domain.Notification{}), "notification.updated": filled(domain.Notification{}), "agent.updated": filled(domain.AgentInfo{}), "login.updated": filled(domain.LoginFlow{}),
		"connection.updated": filled(domain.Connection{}), "channel.updated": filled(channels.Channel{Kind: "telegram"}), "channel.deleted": map[string]string{"id": domain.NewID()},
		"usage.limits": map[string]any{"providers": []usage.Limits{filled(usage.Limits{})}}, "page.updated": filled(domain.Page{}),
		"page.data": filled(domain.PageDataEvent{}), "page.action": filled(domain.PageActionRun{}), "meeting.updated": filled(domain.Meeting{}),
		"meeting.segments": map[string]any{"meetingId": domain.NewID(), "segments": []domain.MeetingSegment{filled(domain.MeetingSegment{})}, "removed": []string{domain.NewID()}, "rev": 3},
		"meetings.setup":   filled(meetings.Setup{Joiner: joiner}), "meetings.upcoming": struct{}{}, "backups.changed": struct{}{}, "server.disk": filled(backup.Disk{Level: "low"}),
		"mail.updated": filled(mailaccounts.Overview{}), calendars.TypeUpdated: filled(calendars.Overview{}), "computer.request": filled(computer.Request{Action: "screenshot", Params: map[string]any{"display": 1}}), "computer.cancel": map[string]string{"requestId": domain.NewID()},
	} {
		put(typ, v)
	}
	// How busy a bot is in the first of these is a matter of luck; the server
	// must have sent the same fields.
	for typ, v := range map[string]map[string]any{
		"bot.status": {"botId": domain.NewID(), "status": filled(domain.BotStatus{})}, "group.status": {"groupId": domain.NewID(), "status": filled(domain.GroupStatus{})},
		"side.updated": {"botId": domain.NewID(), "side": filled(domain.SideChat{})},
	} {
		sent, _ := out[typ].(map[string]any)["data"].(map[string]any)
		if got, want := slices.Sorted(maps.Keys(sent)), slices.Sorted(maps.Keys(v)); !slices.Equal(got, want) {
			t.Errorf("%s has the fields %v, not %v", typ, got, want)
		}
		put(typ, v)
	}
	c.socket(out)

	for _, typ := range eventTypes(t) {
		if out[typ] == nil {
			t.Errorf("no sample of the event %s", typ)
		}
	}
	compare(t, "events.json", out)
}
