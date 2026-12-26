package mailaccounts

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"acorn/internal/mailbox/mailtest"
)

func TestHandler(t *testing.T) {
	d := newDesk(t)
	u := d.mail.User("me@home.test", "pw")
	u.Put("INBOX", mailtest.Mail("1", "kim@work.test", "me@home.test", "Hi", "x"))
	h := d.s.Handler()
	do := func(method, path string, body any, status int) map[string]any {
		t.Helper()
		b, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(string(b))))
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		if strings.Contains(w.Body.String(), "top-secret") {
			t.Fatal("the password is in an answer")
		}
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	u.SetPassword("top-secret")
	if ov := do("GET", "/api/mail", nil, 200); len(ov["accounts"].([]any)) != 0 || ov["keepDays"].(float64) != 90 {
		t.Fatalf("%v", ov)
	}
	in := d.input("me@home.test", "wrong", d.ada.ID)
	e := do("POST", "/api/mail/accounts", in, 422)["error"].(map[string]any)
	if e["code"] != "password" {
		t.Fatalf("%v", e)
	}
	in = d.input("me@home.test", "top-secret", d.ada.ID)
	a := do("POST", "/api/mail/accounts", in, 201)
	id := a["id"].(string)
	path := "/api/mail/accounts/" + id
	if v := do("PATCH", path, map[string]any{"name": "Home", "botIds": []string{d.ada.ID, d.bob.ID}}, 200); v["name"] != "Home" || len(v["botIds"].([]any)) != 2 {
		t.Fatalf("%v", v)
	}
	if v := do("POST", path+"/check", nil, 200); v["status"].(map[string]any)["state"] == StateOffline {
		t.Fatalf("%v", v)
	}
	if v := do("PATCH", "/api/mail/settings", map[string]any{"keepDays": 30}, 200); v["keepDays"].(float64) != 30 {
		t.Fatalf("%v", v)
	}
	do("PATCH", "/api/mail/settings", map[string]any{"keepDays": 31}, 400)
	do("PATCH", "/api/mail/accounts/none", map[string]any{"name": "x"}, 404)
	do("POST", "/api/mail/lookup", map[string]any{"address": "x"}, 422)
	if l := do("POST", "/api/mail/lookup", map[string]any{"address": "anna@gmail.com"}, 200); l["provider"] != "Gmail" || l["found"] != true || l["passwordUrl"] == nil {
		t.Fatalf("%v", l)
	}
	if ov := do("DELETE", path, nil, 200); len(ov["accounts"].([]any)) != 0 {
		t.Fatalf("%v", ov)
	}
}
