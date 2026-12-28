package domain

type Invalid string

func (e Invalid) Error() string { return string(e) }
