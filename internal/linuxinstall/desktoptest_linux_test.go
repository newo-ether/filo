package linuxinstall

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopExecUsesOnlyNativeApplication(t *testing.T) {
	raw := []byte("[Desktop Entry]\nName=ChatGPT\nType=Application\nExec=chatgpt %U\n[Desktop Action Other]\nExec=other %F\n")
	path := "/home/开发 one's $HOME %a \"agent\"/filo"
	patched, err := desktopWithBridge(raw, path)
	if err != nil || !bytes.Contains(patched, []byte(" chatgpt %U\n")) || !bytes.Contains(patched, []byte("Exec=other %F")) ||
		!bytes.Contains(patched, []byte("%%a")) || !bytes.Contains(patched, []byte("\\\\$HOME")) || bytes.Count(patched, []byte("CODEX_CLI_PATH=")) != 1 {
		t.Fatalf("incorrect scoped launch: %s %v", patched, err)
	}
	for _, bad := range []string{"", "Exec=env CODEX_CLI_PATH=custom chatgpt", "Exec=/tmp/other %U", "DBusActivatable=true\nExec=chatgpt %U", "Exec=chatgpt\nExec=chatgpt"} {
		if _, err := desktopWithBridge([]byte("[Desktop Entry]\n"+bad), path); err == nil {
			t.Errorf("unsafe desktop file accepted: %s", bad)
		}
	}
	if _, err := desktopWithBridge(raw, "/bad\nExec=command"); err == nil {
		t.Error("newline accepted")
	}
}

func TestDesktopOverrideLifecycle(t *testing.T) {
	for _, custom := range []bool{false, true} {
		p := testLayout(t)
		name := "chatgpt.desktop"
		path := filepath.Join(p.data, "applications", name)
		bin := filepath.Join(p.root, "bin", DesktopBridge)
		pkg := "[Desktop Entry]\nName=ChatGPT\nExec=chatgpt %U\n"
		user := "[Desktop Entry]\r\nName=My app\r\nExec =  chatgpt --language fr %U\r\n"
		if custom {
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(user), 0644); err != nil {
				t.Fatal(err)
			}
			// The fixture must start with the mode asserted after restore,
			// even in a private user session with umask 077.
			if err := os.Chmod(path, 0644); err != nil {
				t.Fatal(err)
			}
		}
		var files map[string]string
		run := func(on bool) int {
			c := changes{paths: p, owned: files, managed: map[string]string{}}
			if err := c.desktopEntry(name, bin, on, func(string) ([]byte, error) { return []byte(pkg), nil }); err != nil {
				t.Fatal(err)
			}
			if len(c.owned) > 0 {
				t.Fatal("stranded entry")
			}
			for _, ch := range c.files {
				if err := c.apply(ch); err != nil {
					t.Fatal(err)
				}
			}
			files = c.managed
			return len(c.files)
		}
		if run(true) != 1 || run(true) != 0 {
			t.Fatal("repeat changed entry")
		}
		pkg = strings.Replace(pkg, "Name=ChatGPT", "Name=ChatGPT Update", 1)
		if (run(true) == 1) == custom {
			t.Fatal("updated wrong desktop entry")
		}
		now, err := os.ReadFile(path)
		if err != nil || bytes.Count(now, []byte("CODEX_CLI_PATH=")) != 1 || !bytes.Contains(now, []byte(bin)) {
			t.Fatal("bridge missing", err)
		}
		if run(false) != 1 || len(files) != 0 {
			t.Fatal("deselection left a component")
		}
		original, err := os.ReadFile(path)
		if custom {
			info, e := os.Stat(path)
			if err != nil || e != nil || string(original) != user || info.Mode().Perm() != 0644 {
				t.Fatal("did not restore custom command and permissions")
			}
		} else if !os.IsNotExist(err) {
			t.Fatal("generated entry left behind")
		}
	}
}
