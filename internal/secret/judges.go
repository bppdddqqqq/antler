package secret

// Judges reports whether g decides where a credential with no recorded host
// may go -- whether CheckHost hands it to the store's judgement rather than
// letting it through. The interface stays unexported so nothing outside this
// package can claim to judge; this is how internal/cli checks that the store
// every command opens is one that does, since a store that cannot judge
// sends an unbound credential wherever the configuration points.
func Judges(g Getter) bool {
	_, ok := g.(unboundJudge)
	return ok
}
