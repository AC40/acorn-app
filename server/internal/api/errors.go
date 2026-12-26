package api

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/backup"
	"acorn/internal/botfile"
	"acorn/internal/bots"
	"acorn/internal/chatlist"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/features"
	"acorn/internal/files"
	"acorn/internal/gateway"
	"acorn/internal/groups"
	"acorn/internal/httpx"
	"acorn/internal/memory"
	"acorn/internal/routines"
	"acorn/internal/runtime"
	"acorn/internal/secrets"
	"acorn/internal/skills"
	"acorn/internal/store"
	"acorn/internal/threads"
)

var (
	errUnauthorized = httpx.Err(401, "unauthorized", "This device is not signed in to the server.",
		"Pair the app again with a new code from \"acorn pair\" on the server.")
	// errNotConfigured is the answer of a part this server runs without.
	errNotConfigured = httpx.Err(501, "not_configured", "This part of Acorn is not set up on the server yet.",
		"Update the server to a version that includes it, or check the server log.")
)

func notFoundErr(thing string) error {
	return httpx.Err(404, "not_found", "That "+thing+" does not exist.", "It may have been deleted. Refresh and try again.")
}

func invalidErr(msg string) error {
	return httpx.Invalid(sentence(msg), "Check the fields and try again.")
}

// sentence writes the text of an error as a sentence for the user.
func sentence(msg string) string {
	msg = strings.TrimSpace(msg)
	if msg != "" {
		msg = strings.ToUpper(msg[:1]) + msg[1:]
		if !strings.HasSuffix(msg, ".") {
			msg += "."
		}
	}
	return msg
}

// errInvalid are the errors that say what is wrong with the input after their
// own name.
var errInvalid = []error{bots.ErrInvalid, chatlist.ErrInvalid, routines.ErrInvalid, skills.ErrInvalid, memory.ErrImport,
	groups.ErrInvalid, engine.ErrBadTask, engine.ErrBadReply, engine.ErrBadMention}

// inWords puts the errors of the services into words for the user. An error
// that it does not know stays as it is.
func inWords(err error) error {
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		return httpx.Err(413, "too_large", fmt.Sprintf("The request is larger than %d MB.", large.Limit>>20), "Send less data, or a link to it.")
	}
	var rp *runtime.Problem // of agents, providers and updates
	if errors.As(err, &rp) {
		return httpx.Err(cmp.Or(rp.Status, 400), rp.Code, rp.Message, rp.Hint)
	}
	var bp *backup.Problem
	if errors.As(err, &bp) {
		status := 409
		if bp.Code == "invalid_input" || bp.Code == "weak_password" || bp.Code == "wrong_password" || bp.Code == "not_a_backup" || bp.Code == "damaged" {
			status = 400
		}
		return httpx.Err(status, bp.Code, bp.Message, bp.Hint)
	}
	// The errors of a connection that were written for the user.
	var he *gateway.HumanError
	if errors.As(err, &he) {
		return httpx.Err(502, "connection_error", he.Message, he.Hint)
	}
	var fo *features.OffError
	if errors.As(err, &fo) {
		return httpx.Err(409, "feature_off", fo.Error(), fo.Hint())
	}
	var se *secrets.Error
	if errors.As(err, &se) {
		status := 403
		switch se.Code {
		case "conflict":
			status = 409
		case "unknown_secret":
			status = 404
		}
		return httpx.Err(status, se.Code, se.Message, se.Hint)
	}
	var bad domain.Invalid
	if errors.As(err, &bad) {
		return invalidErr(bad.Error())
	}
	for _, kind := range errInvalid {
		if errors.Is(err, kind) {
			return invalidErr(strings.TrimPrefix(err.Error(), kind.Error()+": "))
		}
	}
	switch {
	case errors.Is(err, features.ErrUnknown):
		return invalidErr(err.Error())
	case errors.Is(err, backup.ErrBusy):
		return httpx.Err(409, "backup_busy", "A backup or restore is already running.", "Wait until it is done, or cancel it.")
	case errors.Is(err, backup.ErrNotFound):
		return notFoundErr("backup")
	case errors.Is(err, store.ErrNotFound):
		return notFoundErr("item")
	case errors.Is(err, store.ErrConflict):
		return httpx.Err(409, "conflict", "That name is already taken.", "Choose another name.")
	case errors.Is(err, memory.ErrEmpty):
		return invalidErr("the memory is empty")
	case errors.Is(err, engine.ErrNoRuntime):
		return httpx.Err(409, "brain_unavailable", "No installed brain can run that choice.",
			"Install or sign in to the agent in Settings › Brains, or add an API key.")
	case errors.Is(err, engine.ErrStopped):
		return httpx.Err(503, "stopping", "The server is stopping.", "Try again when it is back.")
	case errors.Is(err, engine.ErrNotQueued):
		return httpx.Err(409, "not_queued", "That message is no longer waiting.", "It may have started already. You can stop the running turn instead.")
	case errors.Is(err, engine.ErrRetried):
		return httpx.Err(409, "already_retried", "The bot already went on with this.", "")
	case errors.Is(err, engine.ErrCannotRetry):
		return httpx.Err(409, "cannot_retry", "This cannot be tried again.", "Send the message again instead.")
	case errors.Is(err, engine.ErrNoReset):
		return httpx.Err(409, "no_reset_time", "It is not known when the limit starts again.", "Try again later.")
	case errors.Is(err, engine.ErrNothingToCompact):
		return httpx.Err(409, "nothing_to_compact", "There is nothing to compact yet.", "")
	case errors.Is(err, engine.ErrAlreadyFresh):
		return httpx.Err(409, "already_fresh", "The session is fresh already.", "")
	case errors.Is(err, engine.ErrCannotUndo):
		return httpx.Err(409, "cannot_undo", "The fresh session is in use already.", "The bot can still find earlier messages with its search.")
	case errors.Is(err, engine.ErrSideBusy):
		return httpx.Err(409, "side_busy", "The bot is still answering.", "Wait for the answer, or stop it first.")
	case errors.Is(err, engine.ErrWorkEnded):
		return httpx.Err(409, "not_running", "This has ended already.", "There is nothing left to stop.")
	case errors.Is(err, engine.ErrCannotStopWork):
		return httpx.Err(409, "cannot_stop", "This cannot be stopped by itself.", "Stop the bot to end everything it does in this turn.")
	case errors.Is(err, approvals.ErrNotPending):
		return httpx.Err(409, "already_decided", "This request was already answered or has expired.", "Refresh the inbox.")
	case errors.Is(err, approvals.ErrBadDecision):
		return invalidErr("decision must be allow_once, allow_always, deny or deny_always")
	case errors.Is(err, approvals.ErrNeedsSecret):
		return httpx.Err(400, "needs_secret", "The bot needs a value here, not a yes.", "Update the app, or add the secret in Settings › Secrets and answer with “Not now”.")
	case errors.Is(err, approvals.ErrBadScope):
		return invalidErr("that rule was not offered on the card")
	case errors.Is(err, approvals.ErrBadEnd):
		return invalidErr(err.Error())
	case errors.Is(err, approvals.ErrBadEdit):
		return httpx.Invalid("The email was not sent: "+strings.TrimPrefix(err.Error(), approvals.ErrBadEdit.Error()+": ")+".", "Correct it on the card and allow it again.")
	case errors.Is(err, approvals.ErrNotEnded):
		return httpx.Err(409, "cannot_ask_again", "The bot cannot be asked for this again.", "Only a request that ended without an answer can be asked again, and only once. Write to the bot instead.")
	case errors.Is(err, skills.ErrNotFound):
		return notFoundErr("skill")
	case errors.Is(err, skills.ErrExists):
		return httpx.Err(409, "skill_exists", "A skill with this name already exists.", "Change the name in the frontmatter, or open the skill and replace its SKILL.md.")
	case errors.Is(err, skills.ErrNoImport):
		return httpx.Err(410, "import_gone", "This import is no longer open.", "Choose the file or the address again.")
	case errors.Is(err, botfile.ErrNoImport):
		return httpx.Err(410, "import_gone", "This import is no longer open.", "Open the file again.")
	case errors.Is(err, botfile.ErrInvalid):
		return httpx.Invalid(sentence(strings.TrimPrefix(err.Error(), botfile.ErrInvalid.Error()+": ")), "") // there are no fields to check in a file
	case errors.Is(err, threads.ErrBadEmoji), errors.Is(err, threads.ErrNotReactable), errors.Is(err, store.ErrTooManyReactions):
		return invalidErr(err.Error())
	case errors.Is(err, files.ErrOutside):
		return httpx.Err(400, "bad_path", "That path is outside the allowed folder.", "Use a path inside the bot's home or the shared folder.")
	case errors.Is(err, store.ErrNoSealer):
		return httpx.Err(500, "no_master_key", "The server cannot encrypt secrets.", "Run \"acorn setup\" on the server to create the master key.")
	}
	return err
}

// decode reads the JSON body of r into v.
func decode(r *http.Request, v any) error { return readable(httpx.Decode(r, v)) }

// decodeOptional is decode for a body that may be left out.
func decodeOptional(r *http.Request, v any) error { return readable(httpx.DecodeOptional(r, v)) }

// readable gives a body that cannot be read the code it has in these routes
// (docs/PROTOCOL.md). What is wrong with it stays in the words.
func readable(err error) error {
	var e *httpx.Error
	if !errors.As(err, &e) {
		return err
	}
	return httpx.Err(400, "bad_request", e.Message, cmp.Or(e.Hint, "Send less at once, or update the app if it keeps happening."))
}

// readBody reads a raw body of at most limit bytes.
func readBody(r *http.Request, limit int64) ([]byte, error) {
	body, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, limit))
	var large *http.MaxBytesError
	if err != nil && !errors.As(err, &large) {
		return nil, httpx.Err(400, "bad_request", "The request body could not be read.", "Send the request again.")
	}
	return body, err
}

// tooLarge puts words for a body over its limit in the place of err. Other
// errors stay: a full disk of the server is not the fault of the sender.
func tooLarge(err error, words *httpx.Error) error {
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		return words
	}
	return err
}

// queryInt reads a whole number, not below low, from the query; def when it is
// not there.
func queryInt(r *http.Request, name string, def, low int) (int, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < low {
		return 0, invalidErr(fmt.Sprintf("%s must be a number from %d on", name, low))
	}
	return n, nil
}

func toNotFound(err error, thing string) error {
	if err == store.ErrNotFound {
		return notFoundErr(thing)
	}
	return err
}
