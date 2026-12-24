package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/auth"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/events"
	"acorn/internal/files"
	"acorn/internal/store"
	"acorn/internal/tools"
)

func deviceID(r *http.Request) string { return auth.DeviceFrom(r.Context()) }

// --- connections ---

func validConnection(in domain.ConnectionInput) error {
	if strings.TrimSpace(in.Name) == "" {
		return invalidErr("a connection needs a name")
	}
	switch in.Transport {
	case "http":
		if in.URL == nil || !(strings.HasPrefix(*in.URL, "https://") || strings.HasPrefix(*in.URL, "http://")) {
			return invalidErr("an HTTP connection needs a URL that starts with https://")
		}
	case "stdio":
		if in.Command == nil || strings.TrimSpace(*in.Command) == "" {
			return invalidErr("a stdio connection needs a command")
		}
	default:
		return invalidErr("transport must be http or stdio")
	}
	for _, list := range [][]domain.NameValue{in.Headers, in.Env} {
		for _, nv := range list {
			if nv.Name == "" || (nv.Value == nil) == (nv.SecretRef == nil) {
				return invalidErr("each header and env entry needs a name and either a value or a secretRef")
			}
		}
	}
	return nil
}

func connAuth(in domain.ConnectionInput) string {
	for _, h := range in.Headers {
		if strings.EqualFold(h.Name, "Authorization") {
			return "header"
		}
	}
	return "none"
}

func (s *Server) listConnections(w http.ResponseWriter, r *http.Request) error {
	cs, err := s.Store.Connections(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, cs)
	return nil
}

func (s *Server) createConnection(w http.ResponseWriter, r *http.Request) error {
	var in domain.ConnectionInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := validConnection(in); err != nil {
		return err
	}
	now := domain.Now()
	c := domain.Connection{ConnectionInput: in, ID: domain.NewID(), Status: "unknown", Auth: connAuth(in),
		Tools: []domain.ConnectionTool{}, CreatedAt: now, UpdatedAt: now}
	if err := s.Store.CreateConnection(r.Context(), c); err != nil {
		return err
	}
	s.Bus.Publish(events.TypeConnection, c)
	writeJSON(w, 201, c)
	return nil
}

func (s *Server) patchConnection(w http.ResponseWriter, r *http.Request) error {
	c, err := s.Store.Connection(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "connection")
	}
	// Decode onto the current input so missing fields stay unchanged.
	in := c.ConnectionInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := validConnection(in); err != nil {
		return err
	}
	c.ConnectionInput = in
	if c.Auth != "oauth" {
		c.Auth = connAuth(in)
	}
	c.Status = "unknown"
	c.UpdatedAt = domain.Now()
	if err := s.Store.UpdateConnection(r.Context(), c); err != nil {
		return err
	}
	s.Connections.Invalidate(c.ID)
	s.Bus.Publish(events.TypeConnection, c)
	writeJSON(w, 200, c)
	return nil
}

func (s *Server) deleteConnection(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.Store.Connection(r.Context(), r.PathValue("id")); err == nil {
		s.Connections.Removing(r.Context(), r.PathValue("id"))
	}
	if err := s.Store.DeleteConnection(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "connection")
	}
	s.Connections.Invalidate(r.PathValue("id"))
	w.WriteHeader(204)
	return nil
}

func (s *Server) testConnection(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.Store.Connection(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "connection")
	}
	c, err := s.Connections.TestConnection(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	s.Bus.Publish(events.TypeConnection, c)
	writeJSON(w, 200, c)
	return nil
}

// oauthReturnURL accepts only the app link acorn://oauth-done (never an
// arbitrary URL: that would be an open redirect) and rebuilds it for the
// connection.
func oauthReturnURL(redirect, connID string) string {
	u, err := url.Parse(redirect)
	if err != nil || u.Scheme != "acorn" || u.Host != "oauth-done" {
		return ""
	}
	return "acorn://oauth-done?connection=" + url.QueryEscape(connID)
}

func (s *Server) startOAuth(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.Store.Connection(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "connection")
	}
	var body struct {
		// Redirect is the app link the browser goes to after a sign-in on
		// the server's page (acorn://oauth-done).
		Redirect string `json:"redirect"`
		// Loopback is the app's own return address
		// (http://127.0.0.1:port/oauth/callback), when it listens on one.
		Loopback string `json:"loopback"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		return errBadJSON
	}
	start, err := s.Connections.StartOAuth(r.Context(), r.PathValue("id"), body.Loopback, oauthReturnURL(body.Redirect, r.PathValue("id")))
	if err != nil {
		return err
	}
	writeJSON(w, 200, start)
	return nil
}

// finishOAuth takes the sign-in answer an app received on its loopback
// address and stores the token.
func (s *Server) finishOAuth(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		State            string `json:"state"`
		Code             string `json:"code"`
		Iss              string `json:"iss"`
		Error            string `json:"error"`
		ErrorDescription string `json:"errorDescription"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
		return errBadJSON
	}
	q := url.Values{}
	for k, v := range map[string]string{"state": body.State, "code": body.Code, "iss": body.Iss, "error": body.Error, "error_description": body.ErrorDescription} {
		if v != "" {
			q.Set(k, v)
		}
	}
	id, err := s.Connections.FinishOAuth(r.Context(), q)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]string{"connectionId": id})
	return nil
}

func (s *Server) catalog(w http.ResponseWriter, r *http.Request) error {
	c, err := s.Connections.Catalog(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, domain.NonNil(c))
	return nil
}

// --- files ---

func (s *Server) root(r *http.Request) (files.Root, error) {
	ref := r.URL.Query().Get("root")
	switch {
	case ref == "shared":
		return s.Files.SharedRoot(), nil
	case strings.HasPrefix(ref, "bot:"):
		b, err := s.Store.Bot(r.Context(), strings.TrimPrefix(ref, "bot:"))
		if err != nil {
			return files.Root{}, notFoundErr("bot")
		}
		if _, err := s.Files.EnsureHome(b.Handle); err != nil {
			return files.Root{}, err
		}
		return s.Files.BotRoot(b.Handle), nil
	}
	return files.Root{}, invalidErr("root must be \"shared\" or \"bot:<id>\"")
}

func fileErr(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return notFoundErr("file")
	}
	return err
}

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request) error {
	root, err := s.root(r)
	if err != nil {
		return err
	}
	if root.Dir == s.Files.SharedDir() {
		_ = os.MkdirAll(root.Dir, 0o755)
	}
	es, err := root.List(r.URL.Query().Get("path"))
	if err != nil {
		return fileErr(err)
	}
	writeJSON(w, 200, es)
	return nil
}

func (s *Server) readFile(w http.ResponseWriter, r *http.Request) error {
	root, err := s.root(r)
	if err != nil {
		return err
	}
	f, fi, err := root.Open(r.URL.Query().Get("path"))
	if err != nil {
		return fileErr(err)
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := f.Read(head)
	_, _ = f.Seek(0, io.SeekStart)
	w.Header().Set("Content-Type", files.MimeType(fi.Name(), head[:n]))
	http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
	return nil
}

// MaxFileWrite is the largest file PUT accepted.
const MaxFileWrite = 512 << 20

func (s *Server) writeFile(w http.ResponseWriter, r *http.Request) error {
	root, err := s.root(r)
	if err != nil {
		return err
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxFileWrite)
	e, err := root.Write(r.URL.Query().Get("path"), r.Body)
	if err != nil {
		return fileErr(err)
	}
	writeJSON(w, 200, e)
	return nil
}

func (s *Server) deleteFile(w http.ResponseWriter, r *http.Request) error {
	root, err := s.root(r)
	if err != nil {
		return err
	}
	if err := root.Delete(r.URL.Query().Get("path")); err != nil {
		return fileErr(err)
	}
	w.WriteHeader(204)
	return nil
}

// --- WebSocket ---

func (s *Server) ws(w http.ResponseWriter, r *http.Request) error {
	s.Hub.Serve(w, r, deviceID(r))
	return nil
}

// --- internal endpoints for `acorn secret run` (bot token) ---

func (s *Server) internalSecrets(w http.ResponseWriter, r *http.Request) error {
	bot, err := s.Store.Bot(r.Context(), auth.BotFrom(r.Context()))
	if err != nil {
		return notFoundErr("bot")
	}
	all, err := s.Store.Secrets(r.Context())
	if err != nil {
		return err
	}
	out := []map[string]string{}
	for _, x := range all {
		if domain.SecretAllowed(x, bot) {
			out = append(out, map[string]string{"name": x.Name, "label": x.Label, "description": x.Description})
		}
	}
	writeJSON(w, 200, out)
	return nil
}

// sessionOf names the session a call of a bot's shell comes from.
func sessionOf(r *http.Request, botID string) string {
	key := engine.CallKey(botID, r.Header.Get("X-Acorn-Group"), r.Header.Get("X-Acorn-Task"))
	if key == botID {
		key = tools.Call{BotID: botID, RoutineID: r.Header.Get(tools.RoutineHeader), SideID: r.Header.Get(tools.SideHeader)}.Session()
	}
	return key
}

// checkTool answers an agent that asks before it uses one of its own tools
// (acorn hook). It waits as long as the user needs.
func (s *Server) checkTool(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Tool  string          `json:"tool"`
		Input json.RawMessage `json:"input"`
		ID    string          `json:"id"`
		Cwd   string          `json:"cwd"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Tool == "" {
		return invalidErr("tool is empty")
	}
	ok, reason := s.Engine.CheckTool(r.Context(), sessionOf(r, auth.BotFrom(r.Context())), engine.ToolCheck{Tool: in.Tool, Input: in.Input, ID: in.ID, Cwd: in.Cwd})
	writeJSON(w, 200, map[string]any{"allowed": ok, "reason": reason})
	return nil
}

func (s *Server) resolveSecrets(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	bot, err := s.Store.Bot(ctx, auth.BotFrom(ctx))
	if err != nil {
		return notFoundErr("bot")
	}
	var in struct {
		Names   []string `json:"names"`
		Command string   `json:"command"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if len(in.Names) == 0 {
		return invalidErr("names is empty")
	}
	for _, n := range in.Names {
		x, err := s.Store.Secret(ctx, n)
		if err != nil {
			return errf(404, "unknown_secret", "There is no secret named "+n+".", "Run \"acorn secret list\" to see the names you may use.")
		}
		if !domain.SecretAllowed(x, bot) {
			return errf(403, "secret_not_allowed", "This bot may not use the secret "+n+".", "The user can allow it in the bot's settings › Secrets.")
		}
	}
	title := "Use secrets " + strings.Join(in.Names, ", ")
	if in.Command != "" {
		title += " for: " + domain.Truncate(in.Command, 80)
	}
	turnID, thread := s.Engine.CurrentTurn(sessionOf(r, bot.ID)), ""
	if id := r.Header.Get(engine.TaskHeader); id != "" {
		// A command in the background has no turn; its thread says who asks.
		if t, err := s.Store.Task(ctx, id); err == nil {
			thread = t.ThreadID
		}
	}
	d := s.Approvals.Check(ctx, approvals.Request{BotID: bot.ID, TurnID: turnID, ThreadID: thread, Session: sessionOf(r, bot.ID), Kind: approvals.KindSecret, Server: "acorn", Tool: "secret_run",
		Title: title, Preview: in.Command, Input: domain.MustJSON(map[string]any{"names": in.Names, "command": in.Command})})
	if !d.Allowed {
		msg, hint := "The user did not allow using these secrets.", "Ask the user, or ask them to add an approval rule."
		if d.Outcome == approvals.OutcomeExpired {
			msg = "Nobody answered the approval request in time."
		}
		if t := d.DenialText(); t != "" {
			msg, hint = t, ""
		} else if d.Answer != "" {
			hint = "Note from the user: " + d.Answer
		}
		return errf(403, "denied", msg, hint)
	}
	values := map[string]string{}
	for _, n := range in.Names {
		v, err := s.Store.SecretValue(ctx, n, domain.Now())
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return notFoundErr("secret")
			}
			return err
		}
		values[n] = v
	}
	writeJSON(w, 200, map[string]any{"values": values})
	return nil
}
