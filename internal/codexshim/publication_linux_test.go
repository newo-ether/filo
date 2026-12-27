package codexshim

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxPublicationMatchesCacheLookup(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("USERPROFILE", "")
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "private cache"))
	path, err := DefaultRuntimePath()
	if err != nil || path != filepath.Join(root, "private cache", "Filo", RuntimeFileName) {
		t.Fatal("wrong default", path, err)
	}
	paths := CandidateRuntimePaths()
	if len(paths) != 1 || paths[0] != path {
		t.Fatalf("reader cannot find desktop's published record: %q", paths)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	release, err := claimPublication(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := claimPublication(path)
	release()
	if err == nil {
		second()
		t.Fatal("two desktop bridges can publish simultaneously")
	}
	next, err := claimPublication(path)
	if err != nil {
		t.Fatal(err)
	}
	next()
	if err = os.Chmod(filepath.Dir(path), 0777); err != nil {
		t.Fatal(err)
	}
	if drop, err := claimPublication(path); err == nil {
		drop()
		t.Fatal("accepted a writable shared directory")
	}
	if err = os.Chmod(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(filepath.Dir(path), "other")
	if err = os.Symlink(path+".publisher", alias+".publisher"); err != nil {
		t.Fatal(err)
	}
	if drop, err := claimPublication(alias); err == nil {
		drop()
		t.Fatal("accepted a symlink publisher")
	}
}

func TestPrivatePublicationReplacesStaleFilesWithoutFollowingLinks(t *testing.T) {
	root := t.TempDir()
	other := filepath.Join(root, "unrelated")
	path := filepath.Join(root, TokenFileName)
	if err := os.WriteFile(other, []byte("other"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, path); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(path, []byte("replacement")); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(other); err != nil || string(data) != "other" {
		t.Fatal("unrelated file changed")
	}
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		t.Fatal("credential not a new private file")
	}
}
