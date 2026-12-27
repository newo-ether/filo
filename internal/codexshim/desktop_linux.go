package codexshim

import (
	"errors"
	"os/exec"
	"path/filepath"
)

// Follow the original package's launcher link. A desktop session must
// never silently fall back to the user's independently installed CLI.
func nativeDesktopCandidates() []string {
	var paths []string
	for _, name := range []string{"chatgpt", "codex-desktop"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		binary, err := filepath.EvalSymlinks(path)
		if err == nil {
			paths = append(paths, filepath.Join(filepath.Dir(binary), "resources", "codex"))
		}
	}
	return append(paths, "/usr/lib/chatgpt/resources/codex", "/opt/ChatGPT/resources/codex")
}
func DesktopExecutable() (string, error) {
	for _, name := range nativeDesktopCandidates() {
		if resolved, err := validateCodexExecutable(name); err == nil {
			return resolved, nil
		}
	}
	return "", errors.New("Desktop runtime is unavailable")
}
