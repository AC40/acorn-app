// Package caldavtest is a small CalDAV server for tests.
package caldavtest

import (
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Name and password of the only user.
const (
	User     = "ada"
	Password = "app-password"
	Mail     = "ada@example.com"
)

// Server keeps calendars in memory. "Home" and "Work" can be changed,
// "Holidays" cannot, "Tasks" holds no events.
type Server struct {
	*httptest.Server
	mu      sync.Mutex
	objects map[string]string // path → data
	tags    map[string]int
	n       int
	down    bool
	pass    string
	shared  []string
	on      func(method, path string) Fault
	// Requests are the methods and paths that came, in order.
	Requests []string
}

// Fault changes how one request goes. The zero Fault changes nothing.
type Fault struct {
	// Status is the answer instead of the right one.
	Status int
	// Done: the server does what was asked all the same.
	Done bool
}

// Home is where the calendars are.
const Home = "/dav/calendars/ada/"

// New starts a server that ends with the test.
func New(t testing.TB) *Server {
	s := &Server{objects: map[string]string{}, tags: map[string]int{}, pass: Password}
	s.Server = httptest.NewServer(s)
	t.Cleanup(s.Close)
	return s
}

// Put stores an object as another program does.
func (s *Server) Put(calendar, name, data string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.put(Home+calendar+"/"+name, strings.ReplaceAll(strings.ReplaceAll(data, "\r\n", "\n"), "\n", "\r\n"))
}

func (s *Server) put(p, data string) {
	s.n++
	s.objects[p], s.tags[p] = data, s.n
}

// Objects returns the data of all objects of a calendar.
func (s *Server) Objects(calendar string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for p, d := range s.objects {
		if path.Dir(p) == Home+calendar {
			out = append(out, d)
		}
	}
	slices.Sort(out)
	return out
}

// On sets a function that sees each request before the server does. It may
// wait, and then this request waits.
func (s *Server) On(f func(method, path string) Fault) { s.mu.Lock(); s.on = f; s.mu.Unlock() }

// Share adds a calendar that belongs to somebody else.
func (s *Server) Share(name string) { s.mu.Lock(); s.shared = append(s.shared, name); s.mu.Unlock() }

// Down makes every answer an error.
func (s *Server) Down(v bool) { s.mu.Lock(); s.down = v; s.mu.Unlock() }

// SetPassword changes the password on the server.
func (s *Server) SetPassword(v string) { s.mu.Lock(); s.pass = v; s.mu.Unlock() }

// Count says how many requests had a method.
func (s *Server) Count(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.Requests {
		if strings.HasPrefix(r, method+" ") {
			n++
		}
	}
	return n
}

func (s *Server) tag(p string) string { return fmt.Sprintf(`"%d"`, s.tags[p]) }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	on := s.on
	s.mu.Unlock()
	var f Fault
	if on != nil {
		f = on(r.Method, r.URL.Path)
	}
	if f.Status == 0 {
		s.serve(w, r)
		return
	}
	if f.Done {
		s.serve(httptest.NewRecorder(), r)
	}
	w.WriteHeader(f.Status)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	p := r.URL.Path
	s.Requests = append(s.Requests, r.Method+" "+p)
	if s.down {
		w.WriteHeader(503)
		return
	}
	if p == "/.well-known/caldav" {
		http.Redirect(w, r, "/dav/", http.StatusMovedPermanently)
		return
	}
	if u, pw, _ := r.BasicAuth(); u != User || pw != s.pass {
		w.WriteHeader(401)
		return
	}
	if r.Method == "PROPFIND" && !strings.HasSuffix(p, "/") {
		p += "/" // a folder, however it is written
	}
	calendar := func(name string) string {
		if name == "Tasks" {
			return answer(Home+name+"/", `<d:resourcetype><d:collection/><c:calendar/></d:resourcetype><d:displayname>Tasks</d:displayname><c:supported-calendar-component-set><c:comp name="VTODO"/></c:supported-calendar-component-set>`)
		}
		rights := `<d:privilege><d:read/></d:privilege><d:privilege><d:write/></d:privilege>`
		if name == "Holidays" {
			rights = `<d:privilege><d:read/></d:privilege>`
		}
		owner := "ada"
		if slices.Contains(s.shared, name) {
			owner = "bob"
		}
		return answer(Home+name+"/", `<d:current-user-principal><d:href>/dav/principals/ada/</d:href></d:current-user-principal><d:resourcetype><d:collection/><c:calendar/></d:resourcetype><d:displayname>`+name+`</d:displayname><d:owner><d:href>/dav/principals/`+owner+`/</d:href></d:owner><a:calendar-color>#ff5733ff</a:calendar-color><d:current-user-privilege-set>`+rights+`</d:current-user-privilege-set><c:supported-calendar-component-set><c:comp name="VEVENT"/></c:supported-calendar-component-set>`)
	}
	names := append([]string{"Home", "Work", "Holidays", "Tasks"}, s.shared...)
	switch {
	case r.Method == "PROPFIND" && p == "/dav/":
		multi(w, answer(p, `<d:current-user-principal><d:href>/dav/principals/ada/</d:href></d:current-user-principal>`))
	case r.Method == "PROPFIND" && p == "/dav/principals/ada/":
		multi(w, answer(p, `<d:current-user-principal><d:href>/dav/principals/ada/</d:href></d:current-user-principal><c:calendar-home-set><d:href>`+Home+`</d:href></c:calendar-home-set><c:calendar-user-address-set><d:href>mailto:Ada@Example.com</d:href></c:calendar-user-address-set>`))
	case r.Method == "PROPFIND" && p == Home:
		list := []string{answer(p, `<d:resourcetype><d:collection/></d:resourcetype>`)}
		for _, name := range names {
			list = append(list, calendar(name))
		}
		multi(w, list...)
	case r.Method == "PROPFIND" && slices.Contains(names, path.Base(p)) && p == Home+path.Base(p)+"/":
		multi(w, calendar(path.Base(p)))
	case r.Method == "REPORT":
		// A server may give more than was asked for, so this one gives all.
		if xml.Unmarshal(body, new(struct {
			XMLName xml.Name `xml:"urn:ietf:params:xml:ns:caldav calendar-query"`
		})) != nil {
			w.WriteHeader(400)
			return
		}
		var all []string
		for q, d := range s.objects {
			if path.Dir(q)+"/" == p {
				all = append(all, answer(q, `<d:getetag>`+html.EscapeString(s.tag(q))+`</d:getetag><c:calendar-data>`+html.EscapeString(d)+`</c:calendar-data>`))
			}
		}
		slices.Sort(all)
		multi(w, all...)
	case r.Method == "GET" && s.objects[p] != "":
		w.Header().Set("ETag", s.tag(p))
		_, _ = io.WriteString(w, s.objects[p])
	case r.Method == "PUT" || r.Method == "DELETE":
		_, there := s.objects[p]
		match := r.Header.Get("If-Match")
		switch {
		case strings.HasPrefix(p, Home+"Holidays/"):
			w.WriteHeader(403)
		case r.Header.Get("If-None-Match") == "*" && there, match != "" && match != s.tag(p):
			w.WriteHeader(412)
		case r.Method == "PUT":
			s.put(p, string(body))
			w.WriteHeader(201)
		case !there:
			w.WriteHeader(404)
		default:
			delete(s.objects, p)
			w.WriteHeader(204)
		}
	default:
		w.WriteHeader(404)
	}
}

func answer(at, props string) string {
	return `<d:response><d:href>` + at + `</d:href><d:propstat><d:prop>` + props + `</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`
}

func multi(w http.ResponseWriter, l ...string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(207)
	_, _ = io.WriteString(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:a="http://apple.com/ns/ical/">`+strings.Join(l, "")+`</d:multistatus>`)
}
