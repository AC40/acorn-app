package voice

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/native"
	"acorn/internal/ownserver"
)

// endpoint is how to reach a provider with OpenAI's audio API.
type endpoint struct {
	by   SpeechProvider
	base string // ends before /audio/speech
	key  string
	http *http.Client
}

// endpointOf is the endpoint of a provider with the address and the key of its
// record.
func endpointOf(id SpeechProvider, base, key string) endpoint {
	base = strings.TrimRight(base, "/")
	switch id {
	case ByOpenAI:
		base = cmp.Or(base, native.DefaultOpenAIURL)
	case ByServer:
		// An address without a path gets the usual one.
		if u, err := url.Parse(base); err == nil && u.Path == "" {
			base += "/v1"
		}
	}
	return endpoint{by: id, base: base, key: key, http: providers[id].http}
}

func (e endpoint) name() string { return providers[e.by].words }

const (
	// shortCall is the limit of a request that does not send a recording.
	shortCall = 2 * time.Minute
	// longCall is the limit of one that does: a long memo takes a server
	// without a graphics card many minutes.
	longCall = 45 * time.Minute
)

// do sends one request and returns the answer, whatever its status.
func (e endpoint) do(ctx context.Context, limit time.Duration, method, path string, body io.Reader, contentType string) (status int, raw []byte, err error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, e.base+path, body)
	if err != nil {
		return 0, nil, err
	}
	if e.key != "" {
		req.Header.Set("Authorization", "Bearer "+e.key)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := e.http.Do(req)
	if err != nil {
		return 0, nil, e.unreachable(err)
	}
	defer res.Body.Close()
	if raw, err = io.ReadAll(io.LimitReader(res.Body, 64<<20)); err != nil {
		return 0, nil, e.unreachable(err)
	}
	return res.StatusCode, raw, nil
}

// ask sends one request and turns a refusal into words.
func (e endpoint) ask(ctx context.Context, limit time.Duration, method, path string, body io.Reader, contentType string) ([]byte, error) {
	status, raw, err := e.do(ctx, limit, method, path, body, contentType)
	if err == nil && status != 200 {
		err = e.refused(status, raw)
	}
	return raw, err
}

// list reads a list of the user's server into out. ok is false when the server
// is there and works but has no such list.
func (e endpoint) list(ctx context.Context, path string, out any) (ok bool, err error) {
	status, raw, err := e.do(ctx, shortCall, "GET", path, nil, "")
	switch {
	case err != nil:
		return false, err
	case status == http.StatusOK:
		return json.Unmarshal(raw, out) == nil, nil
	case status/100 == 3, status == http.StatusUnauthorized, status == http.StatusForbidden, status == http.StatusTooManyRequests,
		status >= 500 && status != http.StatusNotImplemented:
		return false, e.refused(status, raw)
	}
	return false, nil
}

// check asks the user's server for its models. One that has no such list
// answers all the same, and that is all to know here.
func (e endpoint) check(ctx context.Context) error {
	_, err := e.list(ctx, "/models", &struct{}{})
	return err
}

func (e endpoint) unreachable(err error) *httpx.Error {
	why := err.Error()
	if providers[e.by].own {
		why = ownserver.Explain(err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return httpx.Err(502, "speech_unreachable", e.name()+" did not answer in time.", why)
	}
	return httpx.Err(502, "speech_unreachable", e.name()+" could not be reached.", why)
}

// refused reads an error answer: OpenAI's {"error":{"message"}}, or the
// {"detail"} of servers made with FastAPI.
func (e endpoint) refused(status int, raw []byte) *httpx.Error {
	var in struct {
		Error struct {
			Message string `json:"message"`
			Code    any    `json:"code"`
		} `json:"error"`
		Detail any `json:"detail"`
	}
	_ = json.Unmarshal(raw, &in)
	msg := strings.TrimSpace(in.Error.Message)
	if d, ok := in.Detail.(string); ok && msg == "" {
		msg = strings.TrimSpace(d)
	}
	code, _ := in.Error.Code.(string)
	return e.failed(status, code, msg)
}

func (e endpoint) failed(status int, code, msg string) *httpx.Error {
	switch {
	case status == http.StatusUnauthorized, code == "invalid_api_key",
		status == http.StatusForbidden && providers[e.by].own: // what servers made with FastAPI say without a key
		return httpx.Err(502, "speech_key", e.name()+" did not accept the key.", "Check it in Settings › Voice.")
	case code == "insufficient_quota" || status == http.StatusPaymentRequired:
		return httpx.Err(502, "speech_quota", "The "+e.name()+" account has no credit left.", "Add credit there, or use the voice of your device.")
	case status/100 == 3:
		return httpx.Err(502, "speech_error", e.name()+" has moved to another address.", "Enter the new one. Often it is the same with https://.")
	case msg == "":
		return httpx.Err(502, "speech_error", fmt.Sprintf("%s answered %d.", e.name(), status), "")
	}
	return httpx.Err(502, "speech_error", e.name()+": "+domain.Truncate(msg, 300), "")
}

// ServerModels are the models of the user's speech server.
type ServerModels struct {
	Listening []string `json:"listening"`
	Speaking  []string `json:"speaking"`
}

// ServerModels asks the user's speech server what it can do. Speaches says
// what each model is for; for others the name tells, and a name that does
// not is offered for both.
func (s *Service) ServerModels(ctx context.Context) (ServerModels, error) {
	e, err := reach(ctx, s.d.Store, ByServer)
	if err != nil {
		return ServerModels{}, err
	}
	out, ok, err := e.models(ctx)
	if err == nil && !ok {
		err = httpx.Err(502, "speech_error", "Your speech server has no list of models.", "Type the name of the model.")
	}
	return out, err
}

// models is what the server can do; ok is false when it has no such list.
func (e endpoint) models(ctx context.Context) (out ServerModels, ok bool, err error) {
	out = ServerModels{Listening: []string{}, Speaking: []string{}}
	var in struct {
		Data []struct {
			ID   string `json:"id"`
			Task string `json:"task"`
		} `json:"data"`
	}
	if ok, err = e.list(ctx, "/models", &in); err != nil {
		return out, false, err
	}
	for _, m := range in.Data {
		if m.ID == "" {
			continue
		}
		hears, speaks := modelTask(m.ID, m.Task)
		if hears {
			out.Listening = append(out.Listening, m.ID)
		}
		if speaks {
			out.Speaking = append(out.Speaking, m.ID)
		}
	}
	sort.Strings(out.Listening)
	sort.Strings(out.Speaking)
	return out, ok, nil
}

func modelTask(id, task string) (hears, speaks bool) {
	switch task {
	case "automatic-speech-recognition":
		return true, false
	case "text-to-speech":
		return false, true
	case "":
	default:
		return false, false // it finds voices or speakers
	}
	id = strings.ToLower(id)
	for _, w := range []string{"whisper", "transcri", "parakeet", "canary", "stt", "asr"} {
		hears = hears || strings.Contains(id, w)
	}
	for _, w := range []string{"tts", "kokoro", "piper", "speech-", "chatterbox", "orpheus"} {
		speaks = speaks || strings.Contains(id, w)
	}
	if !hears && !speaks {
		return true, true
	}
	return hears, speaks
}

func (s *Service) serverVoices(ctx context.Context) ([]Voice, error) {
	e, err := reach(ctx, s.d.Store, ByServer)
	if err != nil {
		return nil, err
	}
	out, ok, err := e.voices(ctx)
	if err == nil && !ok {
		err = httpx.Err(502, "speech_error", "Your speech server has no list of voices.", "Type the name of the voice.")
	}
	return out, err
}

// voices reads /audio/voices. It is not part of OpenAI's API, but Speaches and
// Kokoro-FastAPI both have it, with names or with objects. ok is false when
// the server has no such list.
func (e endpoint) voices(ctx context.Context) (out []Voice, ok bool, err error) {
	var in struct {
		Voices []json.RawMessage `json:"voices"`
	}
	if ok, err = e.list(ctx, "/audio/voices", &in); err != nil {
		return nil, false, err
	}
	out = []Voice{}
	seen := map[string]bool{}
	for _, r := range in.Voices {
		var v struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Language string `json:"language"`
			Gender   string `json:"gender"`
		}
		if json.Unmarshal(r, &v.ID) != nil && json.Unmarshal(r, &v) != nil {
			continue
		}
		if v.ID == "" {
			v.ID = v.Name
		}
		if v.Name == "" {
			v.Name = v.ID
		}
		if validVoice(v.ID) != nil || seen[v.ID] {
			continue
		}
		seen[v.ID] = true
		labels := map[string]string{}
		if v.Language != "" {
			labels["language"] = v.Language
		}
		if v.Gender != "" {
			labels["gender"] = v.Gender
		}
		out = append(out, Voice{ID: v.ID, Name: v.Name, Category: "premade", Labels: labels})
	}
	return out, ok, nil
}

// serverSpeaks makes speech with the user's server. format is one of
// OpenAI's response formats.
func (e endpoint) serverSpeaks(ctx context.Context, set Settings, text, format string) ([]byte, error) {
	if set.ServerVoice == "" {
		return nil, needsVoice
	}
	in, _ := json.Marshal(map[string]any{"model": set.ServerSpeakModel, "voice": set.ServerVoice, "input": text, "response_format": format, "speed": set.Speed})
	return e.ask(ctx, shortCall, "POST", "/audio/speech", bytes.NewReader(in), "application/json")
}

// writeDown turns a recording into text with OpenAI's API.
func (e endpoint) writeDown(ctx context.Context, set Settings, terms []Term, name string, audio io.Reader) (string, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	names := []string{}
	for _, t := range terms {
		if len(names) < maxKeyterms {
			names = append(names, t.Term)
		}
	}
	if set.ListenWith == ByOpenAI {
		_ = mw.WriteField("model", openAIWrites)
		for _, l := range []string{set.Language, set.SecondLanguage} {
			if l != "" {
				_ = mw.WriteField("languages[]", l)
			}
		}
		for _, n := range names {
			_ = mw.WriteField("keywords[]", n)
		}
	} else {
		_ = mw.WriteField("model", set.ServerListenModel)
		if l := set.only(); l != "" {
			_ = mw.WriteField("language", l)
		}
		if len(names) > 0 { // Whisper writes names as its prompt does
			_ = mw.WriteField("prompt", strings.Join(names, ", "))
		}
	}
	_ = mw.WriteField("response_format", "json")
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(fw, audio); err != nil {
		return "", err
	}
	_ = mw.Close()
	raw, err := e.ask(ctx, longCall, "POST", "/audio/transcriptions", &body, mw.FormDataContentType())
	if err != nil {
		return "", err
	}
	var res struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", httpx.Err(502, "speech_error", e.name()+" gave an answer that is no text.", "")
	}
	return strings.TrimSpace(res.Text), nil
}

// wsURL is where the realtime API of an endpoint is.
func (e endpoint) wsURL(model string) string {
	return e.base + "/realtime?model=" + url.QueryEscape(model)
}
