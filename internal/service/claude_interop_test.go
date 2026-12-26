package service

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/user"
	"path/filepath"
	"testing"
)

// Stage only the shipped Mod and ephemeral private credentials. The caller
// launches a disposable native TUI. No installed Claude files are changed.
func claudeInteropAdapter(t *testing.T, rendezvous string) Adapter {
	t.Helper()
	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	assembly, err := assembleUserSources(map[string]any{
		"sources": []any{claudeCodeSource}, "desktopSid": account.Uid,
	}, home, entryTestToken(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(assembly.close)
	bridge := httptest.NewServer(assembly.bridge)
	t.Cleanup(bridge.Close)
	plugin := filepath.Join(home, "permission-probe")
	for _, name := range []string{".claude-plugin/plugin.json", "hooks/hooks.json", "hooks/register.js", "hooks/desktop.mjs", "hooks/desktop-tools.mjs", "hooks/steering.mjs"} {
		payload, err := os.ReadFile(filepath.Join("..", "claude", "mod", name))
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(plugin, name)
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(target, payload, 0600); err != nil {
			t.Fatal(err)
		}
	}
	config, err := json.Marshal(map[string]any{"url": bridge.URL + "/claude-mod/v1/", "tokenFile": filepath.Join(home, "claude-mod-token"), "sources": []string{claudeCodeSource}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(plugin, "filo-config.json"), config, 0600); err != nil {
		t.Fatal(err)
	}
	if err = writeExclusive(rendezvous+".plugin", []byte(plugin)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(rendezvous + ".plugin") })
	return assembly.adapters[0]
}
