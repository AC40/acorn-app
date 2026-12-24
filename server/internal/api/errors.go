package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/backup"
	"acorn/internal/bots"
	"acorn/internal/chatlist"
	"acorn/internal/engine"
	"acorn/internal/features"
	"acorn/internal/files"
	"acorn/internal/memory"
	"acorn/internal/routines"
	"acorn/internal/skills"
	"acorn/internal/store"
	"acorn/internal/threads"
)

// Error is an API error with a human message and a hint.
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint"`
}

func (e *Error) Error() string { return e.Message }

func errf(status int, code, message, hint string) *Error {
	return &Error{Status: status, Code: code, Message: message, Hint: hint}
}

var (
	errUnauthorized = errf(401, "unauthorized", "This device is not signed in to the server.",
		"Pair the app again with a new code from \"acorn pair\" on the server.")
	errBadJSON = errf(400, "bad_request", "The request could not be read.",
		"Update the app; if it keeps happening, report it.")
)

func notFoundErr(thing string) *Error {
	return errf(404, "not_found", "That "+thing+" does not exist.", "It may have been deleted. Refresh and try again.")
}

func invalidErr(msg string) *Error {
	msg = strings.TrimSpace(msg)
	if msg != "" {
		msg = strings.ToUpper(msg[:1]) + msg[1:]
		if !strings.HasSuffix(msg, ".") {
			msg += "."
		}
	}
	return errf(400, "invalid_input", msg, "Check the fields and try again.")
}

// toAPIError maps service errors to API errors.
func toAPIError(err error) *Error {
	var ae *Error
	if errors.As(err, &ae) {
		return ae
	}
	var bp *backup.Problem
	if errors.As(err, &bp) {
		status := 409
		if bp.Code == "invalid_input" || bp.Code == "weak_password" || bp.Code == "wrong_password" || bp.Code == "not_a_backup" || bp.Code == "damaged" {
			status = 400
		}
		return errf(status, bp.Code, bp.Message, bp.Hint)
	}
	var fo *features.OffError
	if errors.As(err, &fo) {
		return errf(409, "feature_off", fo.Error(), fo.Hint())
	}
	switch {
	case errors.Is(err, features.ErrUnknown):
		return invalidErr(err.Error())
	case errors.Is(err, backup.ErrBusy):
		return errf(409, "backup_busy", "A backup or restore is already running.", "Wait until it is done, or cancel it.")
	case errors.Is(err, backup.ErrNotFound):
		return notFoundErr("backup")
	case errors.Is(err, store.ErrNotFound):
		return notFoundErr("item")
	case errors.Is(err, store.ErrConflict):
		return errf(409, "conflict", "That name is already taken.", "Choose another name.")
	case errors.Is(err, bots.ErrInvalid):
		return invalidErr(strings.TrimPrefix(err.Error(), bots.ErrInvalid.Error()+": "))
	case errors.Is(err, chatlist.ErrInvalid):
		return invalidErr(strings.TrimPrefix(err.Error(), chatlist.ErrInvalid.Error()+": "))
	case errors.Is(err, routines.ErrInvalid):
		return invalidErr(strings.TrimPrefix(err.Error(), routines.ErrInvalid.Error()+": "))
	case errors.Is(err, memory.ErrEmpty):
		return invalidErr("the memory is empty")
	case errors.Is(err, engine.ErrNoRuntime):
		return errf(409, "brain_unavailable", "No installed brain can run that choice.",
			"Install or sign in to the agent in Settings › Brains, or add an API key.")
	case errors.Is(err, engine.ErrNotQueued):
		return errf(409, "not_queued", "That message is no longer waiting.", "It may have started already. You can stop the running turn instead.")
	case errors.Is(err, approvals.ErrNotPending):
		return errf(409, "already_decided", "This request was already answered or has expired.", "Refresh the inbox.")
	case errors.Is(err, approvals.ErrBadDecision):
		return invalidErr("decision must be allow_once, allow_always, deny or deny_always")
	case errors.Is(err, approvals.ErrNeedsSecret):
		return errf(400, "needs_secret", "The bot needs a value here, not a yes.", "Update the app, or add the secret in Settings › Secrets and answer with “Not now”.")
	case errors.Is(err, approvals.ErrBadScope):
		return invalidErr("that rule was not offered on the card")
	case errors.Is(err, approvals.ErrBadEdit):
		return errf(400, "invalid_input", "The email was not sent: "+strings.TrimPrefix(err.Error(), approvals.ErrBadEdit.Error()+": ")+".", "Correct it on the card and allow it again.")
	case errors.Is(err, approvals.ErrNotEnded):
		return errf(409, "cannot_ask_again", "The bot cannot be asked for this again.", "Only a request that ended without an answer can be asked again, and only once. Write to the bot instead.")
	case errors.Is(err, skills.ErrNotFound):
		return notFoundErr("skill")
	case errors.Is(err, skills.ErrExists):
		return errf(409, "skill_exists", "A skill with this name already exists.", "Change the name in the frontmatter, or open the skill and replace its SKILL.md.")
	case errors.Is(err, skills.ErrInvalid):
		return invalidErr(strings.TrimPrefix(err.Error(), skills.ErrInvalid.Error()+": "))
	case errors.Is(err, engine.ErrBadGroup):
		return invalidErr(strings.TrimPrefix(err.Error(), engine.ErrBadGroup.Error()+": "))
	case errors.Is(err, engine.ErrBadTask):
		return invalidErr(strings.TrimPrefix(err.Error(), engine.ErrBadTask.Error()+": "))
	case errors.Is(err, engine.ErrBadReply):
		return invalidErr(strings.TrimPrefix(err.Error(), engine.ErrBadReply.Error()+": "))
	case errors.Is(err, threads.ErrBadEmoji), errors.Is(err, threads.ErrNotReactable), errors.Is(err, store.ErrTooManyReactions):
		return invalidErr(err.Error())
	case errors.Is(err, engine.ErrBadMention):
		return invalidErr(strings.TrimPrefix(err.Error(), engine.ErrBadMention.Error()+": "))
	case errors.Is(err, files.ErrOutside):
		return errf(400, "bad_path", "That path is outside the allowed folder.", "Use a path inside the bot's home or the shared folder.")
	case errors.Is(err, ErrNotConfigured):
		return errf(501, "not_configured", "This part of Acorn is not set up on the server yet.",
			"Update the server to a version that includes it, or check the server log.")
	case errors.Is(err, store.ErrNoSealer):
		return errf(500, "no_master_key", "The server cannot encrypt secrets.", "Run \"acorn setup\" on the server to create the master key.")
	}
	return nil
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	ae := toAPIError(err)
	if ae == nil {
		slog.Error("api: internal error", "method", r.Method, "path", r.URL.Path, "err", err)
		ae = errf(500, "internal", "Something went wrong on the server.", "Try again. If it keeps failing, check the server log (acorn doctor).")
	}
	writeJSON(w, ae.Status, map[string]*Error{"error": ae})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func decode(r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 4<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return errBadJSON
	}
	return nil
}
