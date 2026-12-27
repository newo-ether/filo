package linuxinstall

import (
	"fmt"
	"github.com/newo-ether/filo/internal/localuser"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

type layout struct {
	home, data, config, root, gateway, providers, units, binary, state, receipt string
}

func paths() (layout, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) || home == "/" || os.Getuid() == 0 || os.Getuid() != os.Geteuid() {
		return layout{}, fmt.Errorf("run setup as your normal desktop user without sudo")
	}
	data := localuser.Data()
	config := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(config) {
		config = filepath.Join(home, ".config")
	}
	root := filepath.Join(data, "Filo")
	p := layout{home: home, data: data, config: config, root: root,
		gateway: filepath.Join(root, "gateway"), providers: filepath.Join(root, "providers"), units: filepath.Join(config, "systemd/user"),
		binary: filepath.Join(root, "bin/filo"), state: filepath.Join(root, "install"), receipt: filepath.Join(root, "install/current.json")}
	if !filepath.IsAbs(data) || strings.ContainsAny(home+data+config, "\r\n\x00") {
		return layout{}, fmt.Errorf("invalid desktop profile path")
	}
	return p, nil
}

type client struct {
	id, label string
	detection []string
}

// Keep the product order and identifiers stable for both installers and
// the Desktop manager. Selection is always explicit, even on a new profile.
var clients = []client{
	{"agora-desktop", "Agora Desktop", []string{"agora-desktop", "AgoraDesktop", "@data/applications/com.newoether.AgoraDesktop.desktop", "@home/.local/opt/agora-desktop/AgoraDesktop"}},
	{"codex-desktop", "Codex Desktop", []string{"chatgpt", "codex-desktop", "/usr/lib/chatgpt/resources/codex"}},
	{"codex-cli", "Codex CLI", []string{"codex", "@home/.local/bin/codex", "@home/.codex/packages/standalone/current/bin/codex"}},
	{"claude-code", "Claude Code", []string{"claude", "@home/.local/bin/claude"}},
	{"claude-desktop", "Claude Desktop", []string{"claude-desktop", "/usr/lib/claude-desktop/claude-desktop"}},
	{"opencode", "OpenCode CLI", []string{"@home/.local/bin/opencode", "@home/.opencode/bin/opencode", "opencode"}},
	{"opencode-desktop", "OpenCode Desktop", []string{"/usr/share/applications/ai.opencode.desktop.desktop", "/usr/bin/opencode-desktop", "/usr/share/applications/opencode.desktop", "@data/rune-opencode.stable"}},
	{"deepseek-harness", "DeepSeek Harness", []string{"dsh", "@home/.local/bin/dsh", "@home/.dsh"}},
	{"antigravity-cli", "Antigravity CLI", []string{"agy", "@home/.local/bin/agy"}},
	{"antigravity-desktop", "Antigravity Desktop", []string{"antigravity-app", "/opt/Antigravity/antigravity-app"}},
}

func (p layout) detect(c client) bool {
	for _, v := range c.detection {
		v = strings.NewReplacer("@home/", p.home+"/", "@data/", p.data+"/").Replace(v)
		if filepath.IsAbs(v) {
			if _, err := os.Stat(v); err == nil {
				return true
			}
			continue
		}
		if path, err := exec.LookPath(v); err == nil {
			if c.id == "opencode" && path == "/usr/bin/opencode" {
				if _, err := os.Stat("/usr/share/applications/ai.opencode.desktop.desktop"); err == nil {
					continue
				}
			}
			return true
		}
	}
	return false
}
func (p layout) detected() []string {
	out := []string{}
	for _, c := range clients {
		if p.detect(c) {
			out = append(out, c.id)
		}
	}
	return out
}

func canonical(selected []string) ([]string, error) {
	var out []string
	for _, c := range clients {
		if slices.Contains(selected, c.id) {
			out = append(out, c.id)
		}
	}
	if len(out) == 0 || len(out) != len(selected) {
		return nil, fmt.Errorf("choose at least one client, without duplicate or unknown entries")
	}
	return out, nil
}

func nativeSources(selected []string) []string {
	out := slices.Clone(selected)
	for i, v := range out {
		if v == "deepseek-harness" {
			out[i] = "deepseek-desktop"
		}
	}
	return out
}
