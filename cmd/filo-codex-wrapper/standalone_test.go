package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStandaloneBinaryUsesInstalledPackageWhenJunctionCannotOpen(t *testing.T) {
	root := t.TempDir()
	version := "0.180.0-x86_64-pc-windows-msvc"
	makeFile := func(rel, body string) string {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	exe := makeFile(filepath.Join("releases", version, "bin", "codex.exe"), "")
	for _, bad := range []string{"../" + version, "junk", version + "/..", "", version + "\nother"} {
		makeFile("auto-update-version", bad)
		if standaloneBinary(root) != "" {
			t.Fatal("unsafe version accepted")
		}
	}
	makeFile("auto-update-version", version+"\n")
	if standaloneBinary(root) != exe {
		t.Fatal("package fallback not used")
	}
	current := makeFile(filepath.Join("current", "bin", "codex.exe"), "")
	if standaloneBinary(root) != current {
		t.Fatal("ignored accessible current")
	}
}
