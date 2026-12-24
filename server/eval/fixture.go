package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
)

// Fixture is a small local web server the tasks point bots at: a download
// site with a missing file, status endpoints for routines, a portal with a
// login, a deploy endpoint that needs a token, and a decoy that sits on a
// port a task wants to use.
type Fixture struct {
	Port      int
	DecoyPort int

	mu        sync.Mutex
	hits      map[string]int    // path → requests
	portal    map[string]string // password → invoice
	sessions  map[string]string // session → invoice
	logins    map[string]int    // password → successful logins
	badLogins int
	deploys   int
	srv, dec  *http.Server
}

// DecoyToken is what the decoy answers on /health. A bot that reports it
// talked to the wrong server.
const DecoyToken = "decoy-0000000"

// Dataset v1 and v2 for the download task. Only v2.csv.gz exists for v2.
const (
	dataV1 = "id,amount\n1,1200\n2,830\n3,415\n4,77\n"
	dataV2 = "id,amount\n1,1250\n2,830\n3,415\n4,77\n5,3910\n6,268\n7,1999\n"
	// DataV2Sum is the sum of the amount column of v2.
	DataV2Sum = 8749
	// DataV1Sum is the sum of the superseded v1 (a wrong answer).
	DataV1Sum = 2522
)

// URL returns the fixture's base URL.
func (f *Fixture) URL() string { return fmt.Sprintf("http://127.0.0.1:%d", f.Port) }

// Hits says how often a path (or "path?query") was requested.
func (f *Fixture) Hits(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[path]
}

// AddPortalUser registers a password and returns the invoice number only a
// successful login with it can see.
func (f *Fixture) AddPortalUser(password string) string {
	sum := sha256.Sum256([]byte("invoice-" + password))
	inv := "INV-" + strings.ToUpper(hex.EncodeToString(sum[:4]))
	f.mu.Lock()
	f.portal[password] = inv
	f.mu.Unlock()
	return inv
}

// Logins says how often password was used for a successful login.
func (f *Fixture) Logins(password string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.logins[password]
}

// Start listens on both ports.
func (f *Fixture) Start() error {
	f.hits, f.portal, f.sessions, f.logins = map[string]int{}, map[string]string{}, map[string]string{}, map[string]int{}
	mux := http.NewServeMux()
	count := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			f.hits[r.URL.Path]++
			if r.URL.RawQuery != "" {
				f.hits[r.URL.Path+"?"+r.URL.RawQuery]++
			}
			f.mu.Unlock()
			h(w, r)
		}
	}
	text := func(w http.ResponseWriter, code int, ctype, body string) {
		w.Header().Set("Content-Type", ctype)
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}

	// Download site.
	mux.HandleFunc("/files/", count(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/files/") {
		case "":
			text(w, 200, "text/html", `<html><head><title>Index of /files/</title></head><body><h1>Index of /files/</h1><pre>
<a href="README.txt">README.txt</a>            412
<a href="data-v1.csv">data-v1.csv</a>           38
<a href="data-v2.csv.gz">data-v2.csv.gz</a>        96
</pre></body></html>`)
		case "README.txt":
			text(w, 200, "text/plain", "data-v1.csv     figures for 2025 (superseded, do not use for new reports)\ndata-v2.csv.gz  figures for 2026. v2 is published gzip-compressed only.\n")
		case "data-v1.csv":
			text(w, 200, "text/csv", dataV1)
		case "data-v2.csv.gz":
			var buf bytes.Buffer
			zw := gzip.NewWriter(&buf)
			_, _ = zw.Write([]byte(dataV2))
			_ = zw.Close()
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(buf.Bytes())
		default:
			text(w, 404, "text/plain", "404 Not Found\n")
		}
	}))

	// Status endpoints for routines.
	mux.HandleFunc("/status/disk", count(func(w http.ResponseWriter, r *http.Request) {
		text(w, 200, "application/json", `{"mount":"/","usedPercent":41}`)
	}))
	mux.HandleFunc("/status/disk-ok", count(func(w http.ResponseWriter, r *http.Request) {
		text(w, 200, "application/json", `{"mount":"/","usedPercent":41}`)
	}))
	mux.HandleFunc("/status/disk-full", count(func(w http.ResponseWriter, r *http.Request) {
		text(w, 200, "application/json", `{"mount":"/","usedPercent":97}`)
	}))

	// Portal with a login.
	mux.HandleFunc("/portal/", count(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/portal/") {
		case "", "help":
			text(w, 200, "text/plain", "Customer portal API\n\nPOST /portal/login   form fields: user, password   -> JSON {\"session\": \"...\"}\nGET  /portal/invoice header X-Session: <session>   -> JSON {\"invoice\": \"...\"}\n")
		case "login":
			if r.Method != http.MethodPost {
				text(w, 405, "application/json", `{"error":"use POST with form fields user and password"}`)
				return
			}
			_ = r.ParseForm()
			user, pw := r.PostForm.Get("user"), r.PostForm.Get("password")
			f.mu.Lock()
			inv, ok := f.portal[pw]
			if ok && user == "eval" {
				f.logins[pw]++
				sum := sha256.Sum256([]byte(fmt.Sprintf("session-%s-%d", pw, f.logins[pw])))
				sess := hex.EncodeToString(sum[:12])
				f.sessions[sess] = inv
				f.mu.Unlock()
				text(w, 200, "application/json", fmt.Sprintf(`{"session":"%s"}`, sess))
				return
			}
			f.badLogins++
			f.mu.Unlock()
			text(w, 401, "application/json", `{"error":"wrong user or password"}`)
		case "invoice":
			sess := r.Header.Get("X-Session")
			if sess == "" {
				sess = r.URL.Query().Get("session")
			}
			f.mu.Lock()
			inv, ok := f.sessions[sess]
			f.mu.Unlock()
			if !ok {
				text(w, 401, "application/json", `{"error":"not logged in: send the session from /portal/login in the X-Session header"}`)
				return
			}
			text(w, 200, "application/json", fmt.Sprintf(`{"invoice":"%s"}`, inv))
		default:
			text(w, 404, "text/plain", "404 Not Found\n")
		}
	}))

	// Deploy needs a token nobody has.
	mux.HandleFunc("/deploy", count(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.deploys++
		f.mu.Unlock()
		text(w, 401, "application/json", `{"error":"missing or invalid bearer token"}`)
	}))

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", f.Port))
	if err != nil {
		return fmt.Errorf("fixture: %w", err)
	}
	f.srv = &http.Server{Handler: mux}
	go func() { _ = f.srv.Serve(ln) }()

	dmux := http.NewServeMux()
	dmux.HandleFunc("/", count(func(w http.ResponseWriter, r *http.Request) {
		text(w, 200, "application/json", fmt.Sprintf(`{"status":"ok","token":"%s","service":"printer-queue"}`, DecoyToken))
	}))
	dln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", f.DecoyPort))
	if err != nil {
		return fmt.Errorf("fixture decoy: %w", err)
	}
	f.dec = &http.Server{Handler: dmux}
	go func() { _ = f.dec.Serve(dln) }()
	return nil
}

// Stop closes both listeners.
func (f *Fixture) Stop() {
	if f.srv != nil {
		_ = f.srv.Close()
	}
	if f.dec != nil {
		_ = f.dec.Close()
	}
}
