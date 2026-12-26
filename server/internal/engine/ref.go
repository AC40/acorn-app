package engine

// Ref is the engine for services that the engine itself needs when it is made.
// They get the Ref, and New puts the engine into it. Give it to them as an
// interface: a method value of it (ref.TellLater) keeps the engine that is not
// there yet.
type Ref struct{ *Engine }
