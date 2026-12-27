// Package codexshim owns the Filo side of the Codex Desktop shim contract and
// the shim runtime itself. The shim is a thin proxy Codex Desktop launches
// through CODEX_CLI_PATH: for the Desktop it is an ordinary app-server on
// stdio, while underneath it runs the real native codex.exe on a loopback
// WebSocket endpoint and publishes that endpoint in one private runtime file.
// Filo discovers the file and joins the same endpoint as a second client.
package codexshim

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

// RuntimeFileName is the single published rendezvous inside the Filo directory.
const RuntimeFileName = "codex-desktop-shim.json"

// TokenFileName holds the capability credential the native child reads. It
// lives beside the runtime record and disappears with the shim.
const TokenFileName = "codex-desktop-shim.token"

// tokenPattern is the 256-bit lowercase hexadecimal credential form every
// native consumer of this contract already accepts.
var tokenPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

// RuntimeRecord is the published control-plane endpoint of one running shim.
// StartedAt is RFC 3339 so a stale file can be recognized without trusting the
// producer's clock.
type RuntimeRecord struct {
	Port      int    `json:"port"`
	Token     string `json:"token"`
	PID       int    `json:"pid"`
	CodexPath string `json:"codexPath"`
	StartedAt string `json:"startedAt"`
}

// DefaultDir resolves the private per-user directory. The runtime record never
// lands in a shared location and never hardcodes a user name.
// Inside the Desktop MSIX sandbox LOCALAPPDATA is package-redirected but
// writable, and ordinary processes see the real per-user directory there, so
// LOCALAPPDATA is the writer default; USERPROFILE only backs it up.
func DefaultDir() (string, error) {
	if base := os.Getenv("LOCALAPPDATA"); base != "" {
		return filepath.Join(base, "Filo"), nil
	}
	if base := os.Getenv("USERPROFILE"); base != "" {
		return filepath.Join(base, "AppData", "Local", "Filo"), nil
	}
	if cache, err := os.UserCacheDir(); err == nil && cache != "" {
		return filepath.Join(cache, "Filo"), nil
	}
	return "", errors.New("Cannot resolve the Filo runtime directory")
}

// DefaultRuntimePath resolves the published runtime record path.
func DefaultRuntimePath() (string, error) {
	dir, err := DefaultDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, RuntimeFileName), nil
}

// CandidateRuntimePaths lists record locations a reader must probe. The shim
// writes to its own LOCALAPPDATA, which inside the Desktop sandbox is the
// package-redirected directory; ordinary processes see it under
// USERPROFILE\AppData\Local\Filo and under the Packages glob for the Desktop
// package. Deduplicated and sorted so probing is deterministic.
func CandidateRuntimePaths() []string {
	seen := map[string]bool{}
	out := make([]string, 0, 4)
	add := func(dir string) {
		if dir == "" || seen[dir] {
			return
		}
		seen[dir] = true
		out = append(out, filepath.Join(dir, RuntimeFileName))
	}
	// Linux publishes to the XDG cache directory. Probe the same default
	// as the writer, including when neither Windows environment variable exists.
	if dir, err := DefaultDir(); err == nil {
		add(dir)
	}
	profile := os.Getenv("USERPROFILE")
	if profile != "" {
		add(filepath.Join(profile, "AppData", "Local", "Filo"))
		matches, _ := filepath.Glob(filepath.Join(profile, "AppData", "Local", "Packages",
			"OpenAI.Codex_*", "LocalCache", "Local", "Filo"))
		for _, dir := range matches {
			add(dir)
		}
	}
	sort.Strings(out)
	return out
}

// URL renders the loopback WebSocket endpoint of one record.
func (record RuntimeRecord) URL() string {
	return fmt.Sprintf("ws://127.0.0.1:%d", record.Port)
}

// WriteRuntime publishes one record atomically: the temporary file is complete
// before the rename replaces the rendezvous, so a reader never sees a partial
// record.
func WriteRuntime(path string, record RuntimeRecord) error {
	if !filepath.IsAbs(path) {
		return errors.New("Invalid shim runtime path")
	}
	body, err := json.Marshal(record)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return writePrivate(path, body)
}

// Never reuse a pre-existing file's permissions or follow a stale symlink.
func writePrivate(path string, body []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".codex-shim-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(body)
	closeErr := temp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(temp.Name(), path)
}

// RemoveRuntime deletes the rendezvous, tolerating an already absent file.
func RemoveRuntime(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Discover reads and validates one published record. A missing file is the
// ordinary "shim not running" answer, reported as fs.ErrNotExist so callers
// can keep their default behavior without an error path.
func Discover(path string) (RuntimeRecord, error) {
	var record RuntimeRecord
	body, err := os.ReadFile(path)
	if err != nil {
		return record, err
	}
	if err := json.Unmarshal(body, &record); err != nil {
		return RuntimeRecord{}, errors.New("Invalid shim runtime record")
	}
	if record.Port < 1 || record.Port > 65535 {
		return RuntimeRecord{}, errors.New("Invalid shim runtime port")
	}
	if !tokenPattern.MatchString(record.Token) {
		return RuntimeRecord{}, errors.New("Invalid shim runtime token")
	}
	if record.PID < 1 {
		return RuntimeRecord{}, errors.New("Invalid shim runtime process identity")
	}
	if !filepath.IsAbs(record.CodexPath) {
		return RuntimeRecord{}, errors.New("Invalid shim runtime executable")
	}
	if _, err := time.Parse(time.RFC3339, record.StartedAt); err != nil {
		return RuntimeRecord{}, errors.New("Invalid shim runtime start time")
	}
	return record, nil
}

// ReservePort binds and releases one loopback port for the native child. The
// child rebinds it itself; the short gap is the same race every Filo launcher
// already accepts.
func ReservePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		_ = listener.Close()
		return 0, errors.New("Cannot allocate a loopback port")
	}
	port := address.Port
	if err := listener.Close(); err != nil {
		return 0, err
	}
	return port, nil
}
