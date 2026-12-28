package service

import (
	"path/filepath"
	"strings"
)

func cliEffectivePath(cwd, dir string) string {
	if filepath.IsAbs(dir) {
		return filepath.Clean(dir)
	}
	return filepath.Join(cwd, dir)
}

func cliArgWithValue(arg string) bool {
	switch arg {
	case "-C", "--cd", "--remote", "--remote-auth-token-env", "-c", "--config", "--enable", "--disable", "--env", "-i", "--image", "-m", "--model", "--local-provider", "-p", "--profile", "-s", "--sandbox", "--add-dir", "-a", "--ask-for-approval":
		return true
	}
	return false
}

// Only workspace flags affect the directory. Values for other options,
// the initial prompt after --, and session names are not paths.
func cliWorkspaceFlag(args []string) (int, string, bool) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--":
			return -1, "", false
		case "-C", "--cd":
			if i+1 < len(args) {
				return i + 1, "", true
			}
			return -1, "", true
		default:
			if cliArgWithValue(arg) {
				i++
				continue
			}
			for _, prefix := range []string{"--cd=", "-C=", "-C"} {
				if strings.HasPrefix(arg, prefix) {
					return i, prefix, true
				}
			}
		}
	}
	return -1, "", false
}

func cliLaunchDirectory(cwd string, args []string) string {
	index, prefix, _ := cliWorkspaceFlag(args)
	if index < 0 {
		return cwd
	}
	return cliEffectivePath(cwd, strings.TrimPrefix(args[index], prefix))
}

// CodexRemoteWorkspace keeps relative workspace paths relative to the TUI.
// A server without --cd would otherwise default to its own workdir.
func CodexRemoteWorkspace(cwd string, args []string) []string {
	index, prefix, found := cliWorkspaceFlag(args)
	if !found {
		return append([]string{"--cd", cwd}, args...)
	}
	if index < 0 || len(args[index]) == len(prefix) {
		return args
	}
	result := append([]string(nil), args...)
	result[index] = prefix + cliLaunchDirectory(cwd, args)
	return result
}
