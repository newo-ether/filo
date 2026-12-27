package linuxinstall

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/newo-ether/filo/internal/claude/mod"
	"github.com/newo-ether/filo/internal/nativeplugins"
)

func (c *changes) providerKey(slot, path string, enabled bool) error {
	var data []byte
	if enabled {
		if err := c.paths.check(path, false); err != nil {
			return err
		}
		existing, err := readFile(path, 32)
		if err != nil {
			return err
		}
		data = existing.data
		if data == nil {
			data = make([]byte, 32)
			if _, err := rand.Read(data); err != nil {
				return err
			}
		} else if len(data) != 32 {
			return fmt.Errorf("invalid %s credential", slot)
		} else if _, ok := c.owned[slot]; !ok {
			// A valid pre-provisioned key belongs to the user. Never claim
			// ownership or delete it when the application is deselected.
			return nil
		}
	}
	return c.manage(slot, path, data, 0600)
}

func (c *changes) plugins(before *receipt, after *receipt) error {
	ids := after.Clients
	if !after.Installed {
		ids = nil
	}
	p := c.paths
	for _, id := range []string{"agora-desktop", "deepseek-desktop", "opencode"} {
		key := filepath.Join(p.providers, id+".key")
		if id == "agora-desktop" {
			key = filepath.Join(p.data, "AgoraDesktop", "filo-remote.key")
		}
		if err := c.providerKey(id, key, slices.Contains(nativeSources(ids), id)); err != nil {
			return err
		}
	}
	if err := c.claude(before, after, ids); err != nil {
		return err
	}
	if err := c.opencode(before, after, slices.Contains(ids, "opencode")); err != nil {
		return err
	}
	return c.deepseek(before, after, slices.Contains(ids, "deepseek-harness"))
}

func (p layout) profile(old, variable, fallback string) (string, error) {
	if old != "" {
		fallback = old
	} else if v := os.Getenv(variable); v != "" {
		fallback = v
	}
	if !filepath.IsAbs(fallback) || strings.ContainsAny(fallback, "\r\n\x00") {
		return "", fmt.Errorf("invalid %s", variable)
	}
	if err := p.check(filepath.Join(fallback, ".check"), false); err != nil {
		return "", err
	}
	return filepath.Clean(fallback), nil
}

func (c *changes) claude(before, after *receipt, ids []string) error {
	sources := []string{}
	for _, k := range []string{"claude-code", "claude-desktop"} {
		if slices.Contains(ids, k) {
			sources = append(sources, k)
		}
	}
	if len(sources) == 0 && before.Claude == "" {
		return nil
	}
	base, err := c.paths.profile(before.Claude, "CLAUDE_CONFIG_DIR", filepath.Join(c.paths.home, ".claude"))
	if err != nil {
		return err
	}
	dir := filepath.Join(base, "skills", "filo-observer")
	if len(sources) > 0 {
		after.Claude = base
		if before.Claude == "" {
			if !emptyPluginDir(dir, "hooks", ".claude-plugin") {
				return fmt.Errorf("existing Claude observer directory preserved")
			}
		}
	}
	names := []string{"hooks/register.js", "hooks/desktop.mjs", "hooks/steering.mjs", "hooks/desktop-tools.mjs", "hooks/hooks.json", "filo-config.json", ".claude-plugin/plugin.json"}
	if len(sources) == 0 {
		slices.Reverse(names)
	}
	for _, name := range names {
		var data []byte
		if len(sources) > 0 {
			if name == "filo-config.json" {
				data = encoded(map[string]any{"url": fmt.Sprintf("http://127.0.0.1:%d/claude-mod/v1/", after.Bridge), "tokenFile": filepath.Join(c.paths.root, "claude-mod-token"), "sources": sources})
			} else {
				data, err = mod.Files.ReadFile(name)
				if err == nil && name == "hooks/hooks.json" && slices.Contains(sources, "claude-desktop") {
					data, err = desktopPermissionHook(data, c.paths.binary)
				}
				if err != nil {
					return err
				}
			}
		}
		if err = c.manage("claude/"+name, filepath.Join(dir, name), data, 0600); err != nil {
			return err
		}
	}
	return nil
}

// Place the native command hook inside the owned plugin. No global or
// project settings need editing. Keep the CLI-only Mod byte-for-byte.
func desktopPermissionHook(original []byte, binary string) ([]byte, error) {
	var config map[string]any
	if !filepath.IsAbs(binary) || strings.ContainsAny(binary, "\r\n\x00") || json.Unmarshal(original, &config) != nil ||
		config == nil || config["hooks"] != nil {
		return nil, fmt.Errorf("invalid Claude Desktop hook configuration")
	}
	command := "'" + strings.ReplaceAll(binary, "'", "'\\''") + "' claude-permission"
	hook := map[string]any{"type": "command", "command": command, "timeout": 38}
	config["hooks"] = map[string]any{"PermissionRequest": []any{map[string]any{
		"matcher": "^(Bash|PowerShell|Write|Edit)$", "hooks": []any{hook},
	}}}
	return encoded(config), nil
}

func (c *changes) opencode(before, after *receipt, on bool) error {
	if !on && before.Code == "" {
		return nil
	}
	base, err := c.paths.profile(before.Code, "OPENCODE_CONFIG_DIR", filepath.Join(c.paths.config, "opencode"))
	if err != nil {
		return err
	}
	dir := filepath.Join(base, "plugins/filo-terminal")
	if on {
		if before.Code == "" && !emptyPluginDir(dir) {
			return fmt.Errorf("existing OpenCode plugin directory preserved")
		}
		after.Code = base
	}
	names := []string{"session-pipe.mjs", "tui.mjs", "package.json"}
	if !on {
		slices.Reverse(names)
	}
	for _, name := range names {
		var data []byte
		if on {
			switch name {
			case "package.json":
				data = encoded(map[string]any{"name": "filo-terminal", "type": "module", "version": "1.0.0", "exports": map[string]string{"./tui": "./tui.mjs"}})
			case "tui.mjs":
				data, err = nativeplugins.Files.ReadFile("opencode.mjs")
			default:
				data, err = nativeplugins.Files.ReadFile(name)
			}
			if err != nil {
				return err
			}
		}
		if err = c.manage("opencode/"+name, filepath.Join(dir, name), data, 0600); err != nil {
			return err
		}
	}
	return nil
}

var patchHeader = regexp.MustCompile("^(?:[ \\t]*(?:#[^\\r\\n]*|---[ \\t]*)?\\r?\\n)*")
var emptySequence = regexp.MustCompile("^[ \\t]*\\[[ \\t]*\\][ \\t]*(?:#[^\\r\\n]*)?(?:\\r?\\n[ \\t]*(?:#[^\\r\\n]*)?)*$")
var customMarker = regexp.MustCompile("(?m)^# (?:Begin|End) Filo native sessions|^\\s*- id: filo-[a-f0-9]{16}\\s*$")
var patchSequence = regexp.MustCompile("^(?:-(?:\\s|$)|[ \\t]*(?:#|$))")

func harnessItem(root, build, nl string) string {
	path := filepath.Join(root, "deepseek-"+build+".mjs")
	uri := (&url.URL{Scheme: "file", Path: path}).String()
	return strings.Join([]string{"# Begin Filo native sessions", "- insert:", "    - id: filo-" + build, "      name: '" + strings.ReplaceAll(uri, "'", "''") + "'", "# End Filo native sessions", ""}, nl)
}

// Edit only our exact block. Preserve the user's sequence, BOM, line
// endings and comments, even across upgrade and deselection.
func patchHarness(raw []byte, root, old, next string, created bool) ([]byte, error) {
	if !utf8.Valid(raw) {
		return nil, fmt.Errorf("DeepSeek patch is not UTF-8")
	}
	body := string(raw)
	bom := ""
	if strings.HasPrefix(body, "\ufeff") {
		bom = "\ufeff"
		body = body[3:]
	}
	nl := "\n"
	if strings.Contains(body, "\r\n") {
		nl = "\r\n"
	}
	const note = "# Filo preserved empty sequence: "
	if old != "" && strings.Contains(body, "# Begin Filo native sessions") {
		head, tail, ok := strings.Cut(body, harnessItem(root, old, nl))
		if !ok {
			return nil, fmt.Errorf("DeepSeek integration was edited, kept existing patch")
		}
		if strings.HasPrefix(tail, note) && emptySequence.MatchString(tail[len(note):]) {
			tail = tail[len(note):]
		}
		body = head + tail
	}
	if customMarker.MatchString(body) {
		return nil, fmt.Errorf("unrecognized Filo section, kept existing patch")
	}
	if next != "" {
		pos := len(patchHeader.FindString(body))
		tail := body[pos:]
		if emptySequence.MatchString(tail) {
			tail = note + tail
		} else if !patchSequence.MatchString(tail) {
			return nil, fmt.Errorf("expected a DeepSeek patch sequence")
		}
		body = body[:pos] + harnessItem(root, next, nl) + tail
	} else if created && body == "" || raw == nil {
		return nil, nil
	}
	return []byte(bom + body), nil
}

func (c *changes) deepseek(before, after *receipt, on bool) error {
	if !on && before.HarnessBuild == "" {
		return nil
	}
	base, err := c.paths.profile(before.Harness, "DSH_HOME", filepath.Join(c.paths.home, ".dsh"))
	if err != nil {
		return err
	}
	root := c.paths.providers
	old := before.HarnessBuild
	patch := filepath.Join(base, "cordis.patch.yml")
	current, err := readPatch(patch)
	if err != nil {
		return err
	}
	if on {
		module, e := nativeplugins.Files.ReadFile("deepseek.mjs")
		if e != nil {
			return e
		}
		pipe, e := nativeplugins.Files.ReadFile("session-pipe.mjs")
		if e != nil {
			return e
		}
		build := digest([]byte(digest(module) + digest(pipe)))[:16]
		after.HarnessBuild = build
		after.Harness = base
		after.PatchCreated = before.PatchCreated || current.data == nil
		module = bytes.ReplaceAll(module, []byte("./session-pipe.mjs"), []byte("./session-pipe-"+build+".mjs"))
		if err = c.manage("pipe-"+build, filepath.Join(root, "session-pipe-"+build+".mjs"), pipe, 0600); err != nil {
			return err
		}
		if err = c.manage("harness-"+build, filepath.Join(root, "deepseek-"+build+".mjs"), module, 0600); err != nil {
			return err
		}
	}
	updated, err := patchHarness(current.data, root, old, after.HarnessBuild, before.PatchCreated)
	if err != nil {
		return err
	}
	var next snapshot
	if updated != nil {
		mode := current.mode
		if current.data == nil {
			mode = 0600
		}
		next = snapshot{updated, mode}
	}
	if err = c.append(change{patch, current, next, true}); err != nil {
		return err
	}
	if old != "" && old != after.HarnessBuild {
		if err = c.manage("harness-"+old, filepath.Join(root, "deepseek-"+old+".mjs"), nil, 0); err != nil {
			return err
		}
		return c.manage("pipe-"+old, filepath.Join(root, "session-pipe-"+old+".mjs"), nil, 0)
	}
	return nil
}

// A failed setup can leave empty directories even though all owned files
// have been rolled back. Never adopt a populated third-party plugin.
func emptyPluginDir(dir string, children ...string) bool {
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return true
	}
	if err != nil || !st.IsDir() {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !slices.Contains(children, entry.Name()) || !emptyPluginDir(filepath.Join(dir, entry.Name())) {
			return false
		}
	}
	return true
}
