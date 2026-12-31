package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"acorn/internal/store"
)

const wireAgent = `#!/bin/sh
case "$1" in
paste | device) read -r _ < "$0.pipe" ;;
esac
case "$1" in
paste) printf 'Open https://x.example/oauth?a=1&b=2\nPaste the code here > '; read -r code; [ "$code" = right ]; exit ;;
device) printf 'Open https://x.example/device\nEnter the code ABCD-1234\n'; exec sleep 60 ;;
esac
while read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
  *'"initialize"'*) echo "{\"jsonrpc\":\"2.0\",\"id\":$id,\"result\":{\"protocolVersion\":1,\"agentCapabilities\":{},\"authMethods\":[{\"id\":\"paste\",\"name\":\"Paste\",\"description\":\"With a code\",\"type\":\"terminal\",\"args\":[\"paste\"]},{\"id\":\"device\",\"name\":\"Device\",\"type\":\"terminal\",\"args\":[\"device\"]}]}}" ;;
  *'"session/new"'*) echo "{\"jsonrpc\":\"2.0\",\"id\":$id,\"error\":{\"code\":-32603,\"message\":\"The disk of this computer is <full>.\"}}" ;;
  *) [ -z "$id" ] || echo "{\"jsonrpc\":\"2.0\",\"id\":$id,\"result\":{}}" ;;
  esac
done
`

func TestAgentsAndProvidersOnTheWire(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/registry.json":
			_, _ = io.WriteString(w, `{"agents":[{"id":"x","name":"X","version":"2.0.0","description":"An agent","icon":"https://x.example/i.svg","website":"https://x.example","distribution":{}}]}`)
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"m1","name":"M One","context_length":8000}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer outside.Close()

	data := t.TempDir()
	dir := filepath.Join(AgentsDir(data), "x")
	program := filepath.Join(dir, "v-1.0.0", "agent")
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{
		program:                            wireAgent,
		filepath.Join(dir, "install.json"): `{"id":"x","version":"1.0.0","type":"binary","command":"` + program + `"}`,
		filepath.Join(dir, "models.json"):  `[{"id":"a","name":"A","description":"Fast","contextWindow":1000,"options":[{"id":"effort","name":"Effort","values":["low","high"],"default":"low"}]},{"id":"b","name":"B","description":null,"contextWindow":null,"options":[]}]`,
	} {
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(program+".pipe", 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := New(ctx, Options{DataDir: data, Sealer: store.NewDevSealer(), Full: true, RegistryURL: outside.URL + "/registry.json",
		AgentHome: t.TempDir(), SandboxMode: "off"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	sub, _, _, _ := a.Bus.Subscribe(0, 1000)
	defer sub.Close()
	h := a.API.Handler()

	var flow string
	flowID, startedAt := regexp.MustCompile(`"id":"(lf_[0-9a-f]+)"`), regexp.MustCompile(`"startedAt":"[^"]+Z"`)
	platforms := regexp.MustCompile(`server \([^)]*\)`)
	plain := func(s string) string {
		if m := flowID.FindStringSubmatch(s); m != nil {
			flow = m[1]
			s = strings.ReplaceAll(s, flow, "FLOW")
		}
		s = startedAt.ReplaceAllString(s, `"startedAt":"NOW"`)
		return strings.TrimSpace(platforms.ReplaceAllString(strings.ReplaceAll(s, outside.URL, "URL"), "server"))
	}
	_, tok := addDevice(t, a, "Mac")
	ask := func(method, path, body string) (int, string) {
		r := httptest.NewRequestWithContext(ctx, method, strings.ReplaceAll(path, "FLOW", flow), strings.NewReader(strings.ReplaceAll(body, "URL", outside.URL)))
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, plain(w.Body.String())
	}
	want := func(method, path, body string, status int, answer string) {
		t.Helper()
		var code int
		var got string
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if code, got = ask(method, path, body); code == status && got == answer {
				return
			}
			if method != "GET" {
				break
			}
		}
		t.Fatalf("%s %s: %d\n got %s\nwant %s", method, path, code, got, answer)
	}
	event := func(typ, wanted string) {
		t.Helper()
		var last string
		for end := time.After(20 * time.Second); ; {
			select {
			case e := <-sub.C:
				if e.Type != typ {
					continue
				}
				if last = plain(string(e.Data)); last == wanted {
					return
				}
			case <-end:
				t.Fatalf("event %s\nlast %s\nwant %s", typ, last, wanted)
			}
		}
	}

	models := `[{"id":"a","name":"A","description":"Fast","contextWindow":1000,"options":[{"id":"effort","name":"Effort","values":["low","high"],"default":"low"}]},{"id":"b","name":"B","description":null,"contextWindow":null,"options":[]}]`
	agent := func(auth, methods, rest string) string {
		return `{"id":"x","name":"X","description":"An agent","icon":"https://x.example/i.svg","version":"2.0.0","installed":true,"installing":false,"auth":"` + auth + `","authMethods":` + methods + `,"ready":` + strconv.FormatBool(auth == "ok") + `,"featured":false,"models":` + models + rest + `}`
	}
	methods := `[{"id":"paste","name":"Paste","description":"With a code"},{"id":"device","name":"Device","description":""}]`
	quiet := `,"lastError":null,"installedVersion":"1.0.0","updateAvailable":true,"updating":false,"updateError":null`
	want("GET", "/api/agents", "", 200, `[`+agent("unknown", `[]`, quiet)+`]`)
	want("GET", "/api/agents/x/models", "", 200, models)

	signIn := func(method string) {
		t.Helper()
		want("POST", "/api/agents/x/login", `{"methodId":"`+method+`"}`, 200,
			`{"id":"FLOW","agentId":"x","state":"starting","url":null,"userCode":null,"needsInput":false,"inputPrompt":null,"output":"","message":null,"startedAt":"NOW"}`)
		if err := os.WriteFile(program+".pipe", []byte("\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	signIn("paste")
	waiting := `{"id":"FLOW","agentId":"x","state":"waiting_user","url":"https://x.example/oauth?a=1\u0026b=2","userCode":null,"needsInput":true,"inputPrompt":"Paste the code here \u003e","output":"Open https://x.example/oauth?a=1\u0026b=2\nPaste the code here \u003e ","message":"Open the link, sign in, then paste the code shown on the page.","startedAt":"NOW"}`
	want("GET", "/api/login-flows/FLOW", "", 200, waiting)
	event("login.updated", waiting)
	want("POST", "/api/login-flows/FLOW/input", `{"text":"right"}`, 204, "")
	done := `{"id":"FLOW","agentId":"x","state":"succeeded","url":"https://x.example/oauth?a=1\u0026b=2","userCode":null,"needsInput":false,"inputPrompt":"Paste the code here \u003e","output":"Open https://x.example/oauth?a=1\u0026b=2\nPaste the code here \u003e right\n","message":"Signed in.","startedAt":"NOW"}`
	want("GET", "/api/login-flows/FLOW", "", 200, done)
	event("login.updated", done)
	event("agent.updated", agent("ok", methods, quiet))
	event("agent.updated", agent("unknown", methods, `,"lastError":"session/new: The disk of this computer is \u003cfull\u003e. (code -32603)","installedVersion":"1.0.0","updateAvailable":true,"updating":false,"updateError":null`))
	want("POST", "/api/login-flows/FLOW/input", `{"text":"late"}`, 400, `{"error":{"code":"login_ended","message":"This sign-in has already ended.","hint":""}}`)

	signIn("device")
	withCode := `{"id":"FLOW","agentId":"x","state":"waiting_user","url":"https://x.example/device","userCode":"ABCD-1234","needsInput":false,"inputPrompt":null,"output":"Open https://x.example/device\nEnter the code ABCD-1234\n","message":"Open the link and enter the code ABCD-1234.","startedAt":"NOW"}`
	want("GET", "/api/login-flows/FLOW", "", 200, withCode)
	event("login.updated", withCode)
	want("DELETE", "/api/login-flows/FLOW", "", 204, "")

	want("POST", "/api/agents/x/update", "", 202, `{"started":true}`)
	event("agent.updated", agent("unknown", methods, `,"lastError":"session/new: The disk of this computer is \u003cfull\u003e. (code -32603)","installedVersion":"1.0.0","updateAvailable":true,"updating":true,"updateError":null`))
	event("agent.updated", agent("unknown", methods, `,"lastError":"session/new: The disk of this computer is \u003cfull\u003e. (code -32603)","installedVersion":"1.0.0","updateAvailable":true,"updating":false,"updateError":"X has no download for this server."`))
	want("POST", "/api/agents/nope/install", "", 404, `{"error":{"code":"agent_not_found","message":"There is no agent named nope.","hint":""}}`)
	want("POST", "/api/agents/x/login", `{"methodId":"nope"}`, 400, `{"error":{"code":"login_method_not_found","message":"This agent has no sign-in method nope.","hint":""}}`)

	mine := `{"id":"mine","name":"Mine","kind":"openai_compatible","purpose":"brain","configured":true,"baseUrl":"URL/v1","keyHint":"sk-…a1b2","models":[{"id":"m1","name":"M One","description":null,"contextWindow":8000,"options":[]}],"lastError":null,"typedModels":[],"noModelList":false}`
	want("PUT", "/api/providers/mine", `{"apiKey":"sk-123456a1b2","baseUrl":"URL/v1","name":"Mine"}`, 200, mine)
	want("GET", "/api/providers/mine/models", "", 200, `[{"id":"m1","name":"M One","description":null,"contextWindow":8000,"options":[]}]`)
	want("PUT", "/api/providers/bad", `{"baseUrl":"URL/no"}`, 200, `{"id":"bad","name":"bad","kind":"openai_compatible","purpose":"brain","configured":true,"baseUrl":"URL/no","keyHint":null,"models":[],"lastError":"The endpoint did not list its models (HTTP 404). Check the URL, or type the model ids.","typedModels":[],"noModelList":true}`)
	want("PUT", "/api/providers/bad", `{"kind":"anthropic_compatible","models":["glm-4.6"]}`, 200, `{"id":"bad","name":"bad","kind":"anthropic_compatible","purpose":"brain","configured":true,"baseUrl":"URL/no","keyHint":null,"models":[{"id":"glm-4.6","name":"glm-4.6","description":null,"contextWindow":null,"options":[]}],"lastError":"The provider does not know this model: 404 page not found","typedModels":["glm-4.6"],"noModelList":true}`)
	want("PUT", "/api/providers/bad", `{"kind":"google"}`, 400, `{"error":{"code":"invalid_provider_kind","message":"This provider cannot have the format google.","hint":"An endpoint of your own is openai_compatible or anthropic_compatible."}}`)
	want("PUT", "/api/providers/bad", `{"kind":"openai_compatible","models":[]}`, 200, `{"id":"bad","name":"bad","kind":"openai_compatible","purpose":"brain","configured":true,"baseUrl":"URL/no","keyHint":null,"models":[],"lastError":"The endpoint did not list its models (HTTP 404). Check the URL, or type the model ids.","typedModels":[],"noModelList":true}`)
	gateway := `{"id":"gateway","name":"Gateway","kind":"anthropic_compatible","purpose":"brain","configured":true,"baseUrl":"URL/v1/messages","keyHint":"gw-…a1b2","models":[{"id":"m1","name":"M One","description":null,"contextWindow":8000,"options":[]}],"lastError":null,"typedModels":[],"noModelList":false}`
	want("PUT", "/api/providers/gateway", `{"kind":"anthropic_compatible","apiKey":"gw-123456a1b2","baseUrl":"URL/v1/messages","name":"Gateway"}`, 200, gateway)
	want("GET", "/api/providers/gateway/models", "", 200, `[{"id":"m1","name":"M One","description":null,"contextWindow":8000,"options":[]}]`)
	want("PUT", "/api/providers/bad", `{"baseUrl":""}`, 400, `{"error":{"code":"base_url_required","message":"A custom provider needs a base URL.","hint":"For example https://api.example.com/v1"}}`)
	empty := func(id, name, purpose string) string {
		return `{"id":"` + id + `","name":"` + name + `","kind":"` + id + `","purpose":"` + purpose + `","configured":false,"baseUrl":null,"keyHint":null,"models":[],"lastError":null,"typedModels":[],"noModelList":false},`
	}
	want("DELETE", "/api/providers/bad", "", 204, "")
	want("GET", "/api/providers", "", 200, `[`+empty("anthropic", "Anthropic", "brain")+empty("openai", "OpenAI", "brain")+empty("openrouter", "OpenRouter", "brain")+
		empty("google", "Google Gemini", "brain")+empty("elevenlabs", "ElevenLabs", "voice")+
		`{"id":"voice-server","name":"Own server","kind":"voice_server","purpose":"voice","configured":false,"baseUrl":null,"keyHint":null,"models":[],"lastError":null,"typedModels":[],"noModelList":false},`+gateway+`,`+mine+`]`)
	want("GET", "/api/providers/openai/models", "", 409, `{"error":{"code":"provider_not_configured","message":"The provider openai has no API key.","hint":"Add the key under Settings › Brains."}}`)
}
