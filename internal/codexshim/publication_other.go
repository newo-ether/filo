//go:build !windows

package codexshim

// The installed Desktop shim runs on Windows.
func claimPublication(string) (func(), error) { return func() {}, nil }
