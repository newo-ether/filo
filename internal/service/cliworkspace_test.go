package service

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestRemoteWorkspaceIsTheLaunchingTerminal(t *testing.T) {
	cwd := t.TempDir()
	for _, tt := range []struct {
		in  []string
		dir string
	}{
		{nil, cwd}, {[]string{"--model", "a", "hello"}, cwd},
		{[]string{"--cd", "sub dir", "hello"}, filepath.Join(cwd, "sub dir")},
		{[]string{"-Cchild"}, filepath.Join(cwd, "child")},
		{[]string{"--cd=child"}, filepath.Join(cwd, "child")},
		{[]string{"--cd", filepath.Dir(cwd)}, filepath.Dir(cwd)},
		{[]string{"--", "--cd=literal"}, cwd},
	} {
		old := append([]string(nil), tt.in...)
		args := CodexRemoteWorkspace(cwd, tt.in)
		if dir := cliLaunchDirectory("daemon", args); dir != tt.dir || !slices.Equal(tt.in, old) {
			t.Fatalf("%v resolved to %s", tt.in, dir)
		}
	}
}
