package gateway

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

// HumanError is an error with a message and a hint written for people.
type HumanError struct {
	// State is "error" or "needs_auth".
	State   string
	Message string
	Hint    string
	Err     error
}

func (e *HumanError) Error() string {
	if e.Hint != "" {
		return e.Message + " " + e.Hint
	}
	return e.Message
}

func (e *HumanError) Unwrap() error { return e.Err }

func installHint(cmd string) string {
	switch cmd {
	case "npx", "node", "npm":
		return "Install Node.js on the server (https://nodejs.org), then try again."
	case "uvx", "uv":
		return "Install uv on the server (curl -LsSf https://astral.sh/uv/install.sh | sh), then try again."
	case "docker":
		return "Install Docker on the server, then try again."
	}
	return "Install it on the server or give the full path."
}

// humanize turns a connect error into words a person can act on.
func (u *upstream) humanize(err error) *HumanError {
	var he *HumanError
	if errors.As(err, &he) {
		return he
	}
	if u.lastHTTP != nil {
		code, challenge := u.lastHTTP.get()
		switch code {
		case http.StatusUnauthorized:
			if u.svc.IsLocalT3(u.conn) {
				return &HumanError{State: "error", Err: err, Message: "T3 Code did not accept Acorn's key (it may have been removed in T3 Code).",
					Hint: "Press Test: Acorn gets a new key."}
			}
			h := &HumanError{State: "needs_auth", Err: err, Message: "This server needs you to sign in."}
			if hasOAuthChallenge(challenge) || u.authKind() == "oauth" {
				h.Hint = "Press Sign in to connect your account."
			} else {
				h.Hint = "Add an Authorization header with your API key or token."
			}
			if u.authKind() == "header" {
				h.Message = "The server did not accept the API key or token."
				h.Hint = "Check the Authorization header and the secret it uses."
			}
			return h
		case http.StatusForbidden:
			return &HumanError{State: "error", Err: err, Message: "The server refused access (403).", Hint: "Check that your account or token has access to this server."}
		case http.StatusNotFound:
			return &HumanError{State: "error", Err: err, Message: "There is no MCP server at this URL (404).", Hint: "Check the URL. It often ends in /mcp or /sse."}
		}
	}
	var dnsErr *net.DNSError
	var opErr *net.OpError
	var certErr *x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	msg := err.Error()
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		h := &HumanError{State: "error", Err: err, Message: "The server did not answer in time."}
		if u.conn.Transport == "stdio" {
			h.Hint = "The first start can take long while packages download. Try again."
		} else {
			h.Hint = "Check the URL and that the server is online."
		}
		return u.withStderr(h)
	case errors.As(err, &dnsErr):
		return &HumanError{State: "error", Err: err, Message: fmt.Sprintf("The host name %q could not be found.", dnsErr.Name), Hint: "Check the URL for typos."}
	case errors.Is(err, syscall.ECONNREFUSED):
		return &HumanError{State: "error", Err: err, Message: "The server refused the connection.", Hint: "Check the URL and port, and that the server runs."}
	case errors.As(err, &certErr), errors.As(err, &hostErr):
		return &HumanError{State: "error", Err: err, Message: "The server's HTTPS certificate is not valid.", Hint: "Check the URL; the server may be misconfigured."}
	case errors.As(err, &opErr):
		return &HumanError{State: "error", Err: err, Message: "The server could not be reached: " + opErr.Err.Error() + ".", Hint: "Check the URL and the network."}
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) || u.conn.Transport == "stdio" {
		h := &HumanError{State: "error", Err: err, Message: "The connection's program stopped before it was ready."}
		return u.withStderr(h)
	}
	return &HumanError{State: "error", Err: err, Message: "The connection failed: " + strings.TrimSpace(msg) + "."}
}

func (u *upstream) withStderr(h *HumanError) *HumanError {
	if tail := u.stderrTail(); tail != "" {
		h.Message += " Its last output: " + tail
		if h.Hint == "" {
			h.Hint = "Check the command, its arguments and environment."
		}
	} else if h.Hint == "" {
		h.Hint = "Check the command, its arguments and environment."
	}
	return h
}

func hasOAuthChallenge(headers []string) bool {
	cs, err := oauthex.ParseWWWAuthenticate(headers)
	if err != nil {
		return false
	}
	for _, c := range cs {
		if strings.EqualFold(c.Scheme, "bearer") {
			return true
		}
	}
	return false
}
