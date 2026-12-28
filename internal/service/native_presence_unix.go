//go:build !windows

package service

// Unix checks the descriptor table of each candidate separately.
func presenceProbe(path string) func(uint32) bool {
	return func(pid uint32) bool { return holdsPresence(path, pid) }
}
