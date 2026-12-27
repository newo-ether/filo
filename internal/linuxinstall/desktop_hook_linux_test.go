package linuxinstall

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDesktopPermissionHookUsesInstalledBinary(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Owner's files $USER ; #1")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(root, "filo")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n[ \"$#\" = 1 ] && [ \"$1\" = claude-permission ] && cat\n"), 0700); err != nil {
		t.Fatal(err)
	}
	original := []byte(`{"modules":["./register.js"]}`)
	data, err := desktopPermissionHook(original, bin)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Modules []string
		Hooks   struct {
			PermissionRequest []struct {
				Matcher string
				Hooks   []struct {
					Type, Command string
					Timeout       int
				}
			}
		}
	}
	if json.Unmarshal(data, &config) != nil || len(config.Modules) != 1 || config.Modules[0] != "./register.js" ||
		len(config.Hooks.PermissionRequest) != 1 || len(config.Hooks.PermissionRequest[0].Hooks) != 1 {
		t.Fatal("unexpected plugin")
	}
	hook := config.Hooks.PermissionRequest[0].Hooks[0]
	if hook.Type != "command" || hook.Timeout != 38 {
		t.Fatal(hook)
	}
	if err := exec.Command("/bin/sh", "-c", hook.Command).Run(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"null", `{"hooks":{"other":{}}}`} {
		if _, err := desktopPermissionHook([]byte(bad), bin); err == nil {
			t.Fatal("accepted invalid manifest")
		}
	}
	if _, err := desktopPermissionHook(original, "filo"); err == nil {
		t.Fatal("accepted relative command")
	}
}
