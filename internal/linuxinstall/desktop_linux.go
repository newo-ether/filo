package linuxinstall

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const DesktopBridge = "filo-codex-shim"

var desktopEntries = []string{"chatgpt.desktop", "codex-desktop.desktop", "com.openai.ChatGPT.desktop"}

// Only supply this application with its supported CLI path. XDG decodes
// desktop strings before parsing Exec, which requires two layers of escaping.
// It runs env directly, without a shell. File/URI field codes stay verbatim.
func bridgeEnvironment(path string) string {
	quoted := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "$", "\\$", "`", "\\`", "%", "%%").Replace(path)
	return "/usr/bin/env \"CODEX_CLI_PATH=" + strings.ReplaceAll(quoted, "\\", "\\\\") + "\" "
}

func desktopWithBridge(raw []byte, bridge string) ([]byte, error) {
	if !filepath.IsAbs(bridge) || !utf8.ValidString(bridge) || strings.ContainsAny(bridge, "\x00\r\n\t") ||
		!utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 || bytes.Contains(raw, []byte("CODEX_CLI_PATH=")) {
		return nil, errors.New("unrecognized Codex Desktop environment, original settings preserved")
	}
	lines := strings.Split(string(raw), "\n")
	main, found := false, false
	for i, line := range lines {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "[") {
			main = s == "[Desktop Entry]"
			continue
		}
		if !main {
			continue
		}
		key, value, ok := strings.Cut(s, "=")
		if !ok {
			continue
		}
		if strings.TrimSpace(key) == "DBusActivatable" && strings.TrimSpace(value) == "true" {
			return nil, errors.New("Codex Desktop uses a separate D-Bus launcher")
		}
		if strings.TrimSpace(key) != "Exec" {
			continue
		}
		fields := strings.Fields(value)
		if found || len(fields) == 0 {
			return nil, errors.New("invalid desktop command")
		}
		exe := strings.Trim(fields[0], "\"")
		switch filepath.Base(exe) {
		case "chatgpt", "ChatGPT", "codex-desktop", "codex-launcher":
		default:
			return nil, errors.New("unsupported desktop launcher, existing command preserved")
		}
		pos := strings.IndexByte(line, '=') + 1
		lines[i] = line[:pos] + bridgeEnvironment(bridge) + line[pos:]
		found = true
	}
	if !found {
		return nil, errors.New("missing desktop command")
	}
	return []byte(strings.Join(lines, "\n")), nil
}

func packageEntry(name string) ([]byte, error) {
	// Only consider package data directories, never another user's profile.
	for _, dir := range []string{"/usr/local/share/applications", "/usr/share/applications"} {
		path := filepath.Join(dir, name)
		file, err := os.Open(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		snap, err := readOpened(file, 1<<20)
		file.Close()
		if err != nil || snap.mode&0022 != 0 {
			return nil, fmt.Errorf("invalid packaged %s", name)
		}
		return snap.data, nil
	}
	return nil, nil
}

// Refresh a package-provided override on upgrade. If the user already had
// an entry, or edited our copy, manage only the exact environment prefix.
// A hand-written launcher or a different CLI override is never overwritten.
func (c *changes) desktopEntry(name, bridge string, on bool, original func(string) ([]byte, error)) error {
	path := filepath.Join(c.paths.data, "applications", name)
	slot, custom := "desktop-"+name, "environment-"+name
	known, owned := c.owned[slot]
	_, wasCustom := c.owned[custom]
	if !on && !owned && !wasCustom {
		return nil
	}
	if err := c.paths.check(path, false); err != nil {
		return err
	}
	before, err := readPatch(path)
	if err != nil {
		return err
	}
	delete(c.owned, slot)
	delete(c.owned, custom)
	var after snapshot
	if before.data == nil || owned && digest(before.data) == known {
		if on {
			data, err := original(name)
			if err != nil {
				return err
			}
			if data != nil {
				patched, err := desktopWithBridge(data, bridge)
				if err != nil {
					return err
				}
				after = snapshot{patched, 0600}
				c.managed[slot] = digest(patched)
			}
		}
	} else {
		after = before
		marker := []byte(bridgeEnvironment(bridge))
		if (owned || wasCustom) && bytes.Contains(before.data, marker) {
			if bytes.Count(before.data, marker) != 1 {
				return errors.New("multiple desktop overrides, existing settings preserved")
			}
			after.data = bytes.Replace(before.data, marker, nil, 1)
		}
		if on {
			after.data, err = desktopWithBridge(after.data, bridge)
			if err != nil {
				return err
			}
			c.managed[custom] = digest(after.data)
		}
	}
	return c.append(change{path, before, after, true})
}

// Apply the binary before a desktop entry can refer to it. On deselection
// remove the entry first. An already launched process keeps its open image.
func (c *changes) codexDesktop(on bool, payload []byte) error {
	bridge := filepath.Join(c.paths.root, "bin", DesktopBridge)
	if on {
		if err := c.manage("codex-bridge", bridge, payload, 0700); err != nil {
			return err
		}
	}
	for _, name := range desktopEntries {
		if err := c.desktopEntry(name, bridge, on, packageEntry); err != nil {
			return err
		}
	}
	if !on {
		return c.manage("codex-bridge", bridge, nil, 0)
	}
	return nil
}
