//go:build !windows && !linux

package codexshim

// Other platforms have no installed Desktop bridge.
func claimPublication(string) (func(), error) { return func() {}, nil }
