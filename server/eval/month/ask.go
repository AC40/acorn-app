package month

// Ask puts a question of another test (eval/life) to the judge model, with
// the same settings, retries and cache. The answer is a JSON array of n
// words out of allowed; nil when there was no usable one.
func (m *Model) Ask(prompt string, n int, allowed ...string) []string {
	return m.ask(prompt, n, allowed...)
}
