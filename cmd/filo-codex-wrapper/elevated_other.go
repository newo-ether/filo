//go:build !windows

package main

// currentElevated is always false outside Windows: the wrapper only injects
// there, and every other platform passes through untouched.
func currentElevated() (bool, error) { return false, nil }
