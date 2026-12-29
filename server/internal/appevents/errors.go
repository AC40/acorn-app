package appevents

import "errors"

var (
	ErrSignIn = errors.New("the sign-in is not accepted")
	ErrGone   = errors.New("not found, or this sign-in may not see it")
)
