//go:build !windows

package tunnel

func protect(path string) error { return nil } // os.CreateTemp already uses 0600.
