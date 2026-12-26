// Package httpx is how a handler of the REST API reads a request and answers:
// JSON, or the one error body of docs/PROTOCOL.md. The API and the features
// that serve their own routes share it.
package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
)

// Error is an error with words for the user, and the body the apps get.
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint"`
	// Details is what an app needs to go on by itself.
	Details map[string]any `json:"details,omitempty"`
}

func (e *Error) Error() string { return e.Message }

// Err makes an error. The hint may be empty.
func Err(status int, code, message, hint string) *Error {
	return &Error{Status: status, Code: code, Message: message, Hint: hint}
}

// Invalid is the answer to a field with a bad value.
func Invalid(message, hint string) *Error { return Err(400, "invalid_input", message, hint) }

// ErrInternal is what the user hears about a fault of the server.
var ErrInternal = Err(500, "internal", "Something went wrong on the server.", "Try again. If it keeps failing, check the server log (acorn doctor).")

// HandlerFunc is a handler that returns its error instead of writing it.
type HandlerFunc func(w http.ResponseWriter, r *http.Request) error

func (h HandlerFunc) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := h(w, r); err != nil {
		Fail(w, r, err)
	}
}

// Write answers with v as JSON, or with the status alone when v is nil.
func Write(w http.ResponseWriter, status int, v any) {
	if v == nil {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Fail answers with err. The text of an error that is no *Error can hold paths
// or addresses, so it goes to the log only. The log gets the pattern of the
// route: the address holds ids and what the user searched for.
func Fail(w http.ResponseWriter, r *http.Request, err error) {
	var e *Error
	if !errors.As(err, &e) {
		level := slog.LevelError
		if r.Context().Err() != nil {
			level = slog.LevelInfo // the app hung up, which mostly is the whole cause
		}
		slog.Log(r.Context(), level, "http: a request failed", "route", r.Pattern, "request", w.Header().Get("X-Request-Id"), "err", err)
		e = ErrInternal
	}
	Write(w, e.Status, map[string]*Error{"error": e})
}

// maxBody is the largest JSON body that is read.
const maxBody = 4 << 20

// Decode reads the JSON body of r into v.
func Decode(r *http.Request, v any) error {
	err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBody)).Decode(v)
	var large *http.MaxBytesError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &large):
		return Err(413, "too_large", "The request is too large.", "")
	case err == io.EOF:
		return errNoBody
	}
	// The decoder's own text names Go types, which is of no use to a client.
	var wrong *json.UnmarshalTypeError
	switch {
	case !errors.As(err, &wrong):
		return Invalid("The request is not valid JSON.", "")
	case wrong.Field == "": // the whole body, or a value that a type reads by itself
		return Invalid("The request is not valid: a value has the wrong type.", "")
	}
	return Invalid(fmt.Sprintf("The request is not valid: %q has the wrong type.", wrong.Field), "")
}

var errNoBody = Invalid("The request is not valid: it has no body.", "")

// DecodeOptional is Decode for a body that may be left out.
func DecodeOptional(r *http.Request, v any) error {
	if err := Decode(r, v); err != errNoBody {
		return err
	}
	return nil
}
