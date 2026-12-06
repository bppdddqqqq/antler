// Package empty makes no transport.Client call at all. The inventory must report
// that it reconstructed nothing rather than returning an empty slice: a
// scanner that silently grades nothing is the failure mode this package
// exists to avoid.
package empty

func Nothing() string { return "no call here" }
