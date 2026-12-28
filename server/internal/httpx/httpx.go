package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
)

type Error struct {
	Status  int            `json:"-"`
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Hint    string         `json:"hint"`
	Details map[string]any `json:"details,omitempty"`
}

func (e *Error) Error() string { return e.Message }

func Err(status int, code, message, hint string) *Error {
	return &Error{Status: status, Code: code, Message: message, Hint: hint}
}

func Invalid(message, hint string) *Error { return Err(400, "invalid_input", message, hint) }

var ErrInternal = Err(500, "internal", "Something went wrong on the server.", "Try again. If it keeps failing, check the server log (acorn doctor).")

type HandlerFunc func(w http.ResponseWriter, r *http.Request) error

func (h HandlerFunc) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := h(w, r); err != nil {
		Fail(w, r, err)
	}
}

func Write(w http.ResponseWriter, status int, v any) {
	if v == nil {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func Fail(w http.ResponseWriter, r *http.Request, err error) {
	var e *Error
	if !errors.As(err, &e) {
		level := slog.LevelError
		if r.Context().Err() != nil {
			level = slog.LevelInfo
		}
		slog.Log(r.Context(), level, "http: a request failed", "route", r.Pattern, "request", w.Header().Get("X-Request-Id"), "err", err)
		e = ErrInternal
	}
	Write(w, e.Status, map[string]*Error{"error": e})
}

const maxBody = 4 << 20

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
	var wrong *json.UnmarshalTypeError
	switch {
	case !errors.As(err, &wrong):
		return Invalid("The request is not valid JSON.", "")
	case wrong.Field == "":
		return Invalid("The request is not valid: a value has the wrong type.", "")
	}
	return Invalid(fmt.Sprintf("The request is not valid: %q has the wrong type.", wrong.Field), "")
}

var errNoBody = Invalid("The request is not valid: it has no body.", "")

func DecodeOptional(r *http.Request, v any) error {
	if err := Decode(r, v); err != errNoBody {
		return err
	}
	return nil
}
