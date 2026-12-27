//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRetireImagesRejectsExternalRoots(t *testing.T) {
	if run([]string{"-RetireImages", t.TempDir()}) != 2 {
		t.Fatal("accepted a directory argument")
	}
	if run([]string{"-RetireImages"}) != 1 {
		t.Fatal("accepted an uninstalled launcher")
	}
}

func TestRetireImagesOnlyRemovesReleasedFiloReplacements(t *testing.T) {
	bin := t.TempDir()
	const suffix = ".164c85223445474f86305e18d3bb63d3.old"
	// Use the real PE build metadata of both commands. No candidate is executed.
	build := func(command string) []byte {
		t.Helper()
		target := filepath.Join(bin, command+".exe")
		cmd := exec.Command("go", "build", "-o", target, "../"+command)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v %s", command, err, out)
		}
		b, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	gateway, shim := build("filo"), build("filo-codex-shim")
	write := func(name string, content []byte) string {
		t.Helper()
		path := filepath.Join(bin, name)
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	held := write("filo.exe"+suffix, gateway)
	old := write("filo-codex-shim.exe"+suffix, shim)
	legacy := write("filo-codex-shim"+suffix, shim)
	preserve := []string{
		filepath.Join(bin, "filo.exe"), filepath.Join(bin, "filo-codex-shim.exe"),
		write("filo.exe.manual.old", gateway),
		write("filo.exe.764c85223445474f86305e18d3bb63d3.old", shim),
		write("filo.exe.864c85223445474f86305e18d3bb63d3.old", []byte("unrelated")),
		write("other.exe"+suffix, gateway),
	}
	link := filepath.Join(bin, "filo.exe.964c85223445474f86305e18d3bb63d3.old")
	if err := os.Link(preserve[0], link); err == nil {
		preserve = append(preserve, link)
	}
	alias := filepath.Join(bin, "filo-codex-shim.exe.a64c85223445474f86305e18d3bb63d3.old")
	if err := os.Symlink(preserve[1], alias); err == nil {
		preserve = append(preserve, alias)
	}
	locked, err := os.Open(held)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = locked.Close() })
	check := func(path string, want bool) {
		t.Helper()
		_, err := os.Lstat(path)
		if (want && err != nil) || (!want && !os.IsNotExist(err)) {
			t.Fatalf("%s: expected present=%v, stat=%v", path, want, err)
		}
	}
	if err := retireImages(bin); err != nil {
		t.Fatal(err)
	}
	check(held, true)
	check(old, false)
	check(legacy, false)
	if err := locked.Close(); err != nil {
		t.Fatal(err)
	}
	if err := retireImages(bin); err != nil {
		t.Fatal(err)
	}
	check(held, false)
	for _, path := range preserve {
		check(path, true)
	}
}
