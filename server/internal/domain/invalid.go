package domain

// Invalid says in a sentence for people what is wrong with their input.
type Invalid string

func (e Invalid) Error() string { return string(e) }
