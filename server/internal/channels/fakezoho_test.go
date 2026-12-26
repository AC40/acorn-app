package channels_test

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeZoho is the Zoho accounts server (OAuth) and the Mail API in one.
type fakeZoho struct {
	t   *testing.T
	srv *httptest.Server

	mu           sync.Mutex
	clientID     string
	clientSecret string
	grantCodes   map[string]bool
	refresh      string // the valid refresh token
	access       map[string]bool
	tokenCalls   int
	aliases      []string // extra confirmed addresses of the account
	folders      []zFolder
	msgs         map[string]*zMsg
	nextID       int64
	sends        []map[string]any
	reads        map[string][]string // msgID → "header"/"content"/… reads
	broken       string              // paths with this in them fail
	onAttachment func()              // runs before a file is sent
}

func (f *fakeZoho) breakAt(part string) { f.mu.Lock(); f.broken = part; f.mu.Unlock() }

type zFolder struct {
	ID, Name, Type string
}

type zMsg struct {
	ID       string
	Folder   string
	Received int64
	From     string // address
	FromName string
	To, Cc   string
	Subject  string
	Trace    string // header lines that Zoho puts on top
	Headers  string // extra raw header lines of the sender
	Body     string // HTML
	Atts     map[string][]byte
}

const zAccountID = "1234567890123456789" // larger than float64 keeps exactly

func newFakeZoho(t *testing.T) *fakeZoho {
	f := &fakeZoho{t: t, clientID: "1000.CLIENT", clientSecret: "client-secret-value", grantCodes: map[string]bool{"1000.good-code": true},
		access: map[string]bool{}, msgs: map[string]*zMsg{}, nextID: 1700000000000100000, reads: map[string][]string{},
		folders: []zFolder{{"9000000002014", "Inbox", "Inbox"}, {"9000000002022", "Sent", "Sent"}}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeZoho) json(w http.ResponseWriter, code int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"status": map[string]any{"code": code, "description": http.StatusText(code)}, "data": data})
}

// add puts a mail into a folder and returns its id.
func (f *fakeZoho) add(folder string, m zMsg) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID += 7
	m.ID = strconv.FormatInt(f.nextID, 10)
	m.Folder = folder
	if m.Received == 0 {
		m.Received = 1765000000000 + f.nextID%100000*1000
	}
	f.msgs[m.ID] = &m
	return m.ID
}

// folder is the id of the folder with a name, "" when there is none.
func (f *fakeZoho) folder(name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, x := range f.folders {
		if x.Name == name {
			return x.ID
		}
	}
	return ""
}

func (f *fakeZoho) folderOf(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if m := f.msgs[id]; m != nil {
		return m.Folder
	}
	return ""
}

func (f *fakeZoho) readsOf(id string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.reads[id]...)
}

func (f *fakeZoho) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/oauth/v2/token" {
		_ = r.ParseForm()
		f.tokenCalls++
		w.Header().Set("Content-Type", "application/json")
		if r.Form.Get("client_id") != f.clientID || r.Form.Get("client_secret") != f.clientSecret {
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_client"})
			return
		}
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			if !f.grantCodes[r.Form.Get("code")] {
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_code"})
				return
			}
			delete(f.grantCodes, r.Form.Get("code"))
			f.refresh = fmt.Sprintf("1000.refresh-%d", f.tokenCalls)
			at := fmt.Sprintf("1000.access-%d", f.tokenCalls)
			f.access[at] = true
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": at, "refresh_token": f.refresh, "expires_in": 3600, "api_domain": "https://www.zohoapis.eu", "token_type": "Bearer"})
		case "refresh_token":
			if r.Form.Get("refresh_token") != f.refresh || f.refresh == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_code"})
				return
			}
			at := fmt.Sprintf("1000.access-%d", f.tokenCalls)
			f.access[at] = true
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": at, "expires_in": 3600, "api_domain": "https://www.zohoapis.eu", "token_type": "Bearer"})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "unsupported_grant_type"})
		}
		return
	}
	auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Zoho-oauthtoken ")
	if !f.access[auth] {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(401)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": map[string]any{"code": 401, "description": "Invalid Input"},
			"data": map[string]any{"errorCode": "INVALID_OAUTHTOKEN"}})
		return
	}
	p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// p: api accounts {acc} ...
	if len(p) == 2 && p[1] == "accounts" {
		addrs := []map[string]any{{"mailId": "me@example.com", "isPrimary": true, "isAlias": false, "isConfirmed": true}}
		for _, a := range f.aliases {
			addrs = append(addrs, map[string]any{"mailId": a, "isPrimary": false, "isAlias": true, "isConfirmed": true})
		}
		// The account id is sent as a bare JSON number, as Zoho does in places.
		w.Header().Set("Content-Type", "application/json")
		raw := fmt.Sprintf(`{"status":{"code":200,"description":"success"},"data":[{"accountId":%s,"primaryEmailAddress":"me@example.com","mailboxAddress":"me@example.com","emailAddress":%s,"sendMailDetails":[]}]}`,
			zAccountID, mustJSON(addrs))
		_, _ = w.Write([]byte(raw))
		return
	}
	if len(p) < 4 || p[2] != zAccountID {
		f.json(w, 404, map[string]any{"errorCode": "URL_RULE_NOT_CONFIGURED"})
		return
	}
	rest := p[3:]
	if f.broken != "" && strings.Contains(r.URL.Path+r.Method, f.broken) {
		f.json(w, 500, map[string]any{"errorCode": "INTERNAL"})
		return
	}
	switch {
	case len(rest) == 1 && rest[0] == "folders" && r.Method == "GET":
		var out []map[string]any
		for _, fo := range f.folders {
			out = append(out, map[string]any{"folderId": fo.ID, "folderName": fo.Name, "folderType": fo.Type, "path": "/" + fo.Name})
		}
		f.json(w, 200, out)
	case len(rest) == 1 && rest[0] == "folders" && r.Method == "POST":
		var in struct {
			FolderName string `json:"folderName"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		fo := zFolder{ID: fmt.Sprint(9000000003000 + len(f.folders)), Name: in.FolderName, Type: "Inbox"}
		f.folders = append(f.folders, fo)
		f.json(w, 201, map[string]any{"folderId": fo.ID, "folderName": fo.Name, "path": "/" + fo.Name})
	case len(rest) == 2 && rest[0] == "messages" && rest[1] == "view":
		q := r.URL.Query()
		if q.Get("includeto") != "true" {
			f.t.Errorf("list without includeto")
		}
		var list []*zMsg
		for _, m := range f.msgs {
			if m.Folder == q.Get("folderId") {
				list = append(list, m)
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Received > list[j].Received })
		start, _ := strconv.Atoi(q.Get("start"))
		limit, _ := strconv.Atoi(q.Get("limit"))
		var out []map[string]any
		for i := start - 1; i >= 0 && i < len(list) && len(out) < limit; i++ {
			m := list[i]
			cc := "Not Provided"
			if m.Cc != "" {
				cc = html.EscapeString(m.Cc)
			}
			has := "0"
			if len(m.Atts) > 0 {
				has = "1"
			}
			out = append(out, map[string]any{"messageId": m.ID, "folderId": m.Folder, "subject": m.Subject, "sender": m.FromName,
				"fromAddress": m.From, "toAddress": html.EscapeString(m.To), "ccAddress": cc, "receivedTime": fmt.Sprint(m.Received),
				"sentDateInGMT": fmt.Sprint(m.Received - 5000), "hasAttachment": has, "summary": "…"})
		}
		if out == nil {
			out = []map[string]any{}
		}
		f.json(w, 200, out)
	case len(rest) == 1 && rest[0] == "updatemessage" && r.Method == "PUT":
		var in struct {
			Mode         string        `json:"mode"`
			DestFolderID json.Number   `json:"destfolderId"`
			MessageID    []json.Number `json:"messageId"`
		}
		dec := json.NewDecoder(r.Body)
		dec.UseNumber()
		if err := dec.Decode(&in); err != nil || in.Mode != "moveMessage" {
			f.json(w, 400, map[string]any{"errorCode": "INVALID_INPUT", "moreInfo": "bad move"})
			return
		}
		for _, id := range in.MessageID {
			m := f.msgs[id.String()]
			if m == nil {
				f.json(w, 400, map[string]any{"errorCode": "INVALID_INPUT", "moreInfo": "Message id " + id.String() + " is invalid"})
				return
			}
			m.Folder = in.DestFolderID.String()
		}
		f.json(w, 200, nil)
	case len(rest) == 4 && rest[0] == "folders" && rest[2] == "messages" || len(rest) == 6 && rest[4] == "attachments":
		m := f.msgs[rest[3]]
		if m == nil || m.Folder != rest[1] {
			f.json(w, 400, map[string]any{"errorCode": "INVALID_INPUT", "moreInfo": "Message is not in this folder"})
			return
		}
		f.reads[m.ID] = append(f.reads[m.ID], rest[len(rest)-1])
		if len(rest) == 6 {
			if f.onAttachment != nil {
				f.onAttachment()
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(m.Atts[rest[5]])
			return
		}
		f.t.Errorf("unexpected path %s", r.URL.Path)
	case len(rest) == 5 && rest[0] == "folders" && rest[2] == "messages":
		m := f.msgs[rest[3]]
		if m == nil || m.Folder != rest[1] {
			f.json(w, 400, map[string]any{"errorCode": "INVALID_INPUT", "moreInfo": "Message is not in this folder"})
			return
		}
		f.reads[m.ID] = append(f.reads[m.ID], rest[4])
		switch rest[4] {
		case "header":
			hdr := m.Trace + "Received: from mail.example (mail.example [192.0.2.1])\r\n\tby mx.zohomail.eu with SMTPS id 1; Thu, 18 Dec 2026 10:00:01 +0100\r\n" + m.Headers
			hdr += fmt.Sprintf("Date: Thu, 18 Dec 2026 10:00:00 +0100\r\nFrom: %s <%s>\r\nTo: %s\r\nSubject: %s\r\nMessage-Id: <%s@mail.example>\r\n", m.FromName, m.From, m.To, m.Subject, m.ID)
			if m.Cc != "" {
				hdr += "Cc: " + m.Cc + "\r\n"
			}
			f.json(w, 200, map[string]any{"headerContent": hdr, "messageId": json.Number(m.ID)})
		case "content":
			f.json(w, 200, map[string]any{"content": m.Body, "messageId": json.Number(m.ID)})
		case "attachmentinfo":
			var atts []map[string]any
			var names []string
			for n := range m.Atts {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, n := range names {
				atts = append(atts, map[string]any{"attachmentId": n, "attachmentName": n, "attachmentSize": len(m.Atts[n])})
			}
			f.json(w, 200, map[string]any{"attachments": atts, "messageId": m.ID})
		default:
			f.json(w, 404, nil)
		}
	case (len(rest) == 1 || len(rest) == 2) && rest[0] == "messages" && r.Method == "POST":
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		from, _ := in["fromAddress"].(string)
		allowed := from == "me@example.com"
		for _, a := range f.aliases {
			allowed = allowed || from == a
		}
		if !allowed {
			f.json(w, 400, map[string]any{"errorCode": "INVALID_FROM", "moreInfo": "from address not allowed"})
			return
		}
		if len(rest) == 2 {
			in["replyTo"] = rest[1]
		}
		f.sends = append(f.sends, in)
		f.json(w, 200, map[string]any{"messageId": "1"})
	default:
		f.json(w, 404, map[string]any{"errorCode": "URL_RULE_NOT_CONFIGURED", "moreInfo": r.Method + " " + r.URL.Path})
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
