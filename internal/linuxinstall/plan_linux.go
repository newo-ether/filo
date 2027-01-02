package linuxinstall

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/newo-ether/filo/internal/localuser"
	"github.com/newo-ether/filo/internal/service"
	"github.com/newo-ether/filo/internal/tunnel"
	"golang.org/x/sys/unix"
	"maps"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type receipt struct {
	Transport                           string `json:",omitempty"`
	Schema                              int
	UID, Data, Config                   string
	Installed                           bool
	Revision                            string
	Modified                            bool
	Clients                             []string
	Bind                                string
	Port, Worker, Bridge                int
	Claude, Code, Harness, HarnessBuild string
	PatchCreated                        bool
	Files                               map[string]string
}

var tagPattern = regexp.MustCompile("^[a-f0-9]{16}$")
var filePattern = regexp.MustCompile("^[a-f0-9]{64}$")

func (p layout) previous() (receipt, snapshot, error) {
	var r receipt
	if err := p.check(p.receipt, false); err != nil {
		return r, snapshot{}, err
	}
	old, err := readFile(p.receipt, 65536)
	if err != nil || old.data == nil {
		return r, old, err
	}
	invalid := errors.New("unrecognized Filo profile, existing files preserved")
	if json.Unmarshal(old.data, &r) != nil || r.Schema != 1 || r.UID != localuser.UID() || r.Data != p.data || r.Config != p.config || r.Files == nil ||
		(r.HarnessBuild != "" && !tagPattern.MatchString(r.HarnessBuild)) || !r.validNetwork() {
		return r, old, invalid
	}
	if _, err = canonical(r.Clients); err != nil {
		return r, old, invalid
	}
	for _, hash := range r.Files {
		if !filePattern.MatchString(hash) {
			return r, old, invalid
		}
	}
	return r, old, nil
}

func (r receipt) validNetwork() bool {
	a := net.ParseIP(r.Bind)
	if a == nil || a.To4() == nil || a.String() != r.Bind {
		return false
	}
	ip := a.To4()
	if r.Bind != "127.0.0.1" && r.Bind != "0.0.0.0" && !(ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127) {
		return false
	}
	return r.Port >= 1024 && r.Port < 65536 && r.Worker >= 1024 && r.Worker < 65536 && r.Bridge >= 1024 && r.Bridge < 65536 &&
		r.Port != r.Worker && r.Bridge != r.Port && r.Bridge != r.Worker && r.Bridge != 7437
}

func availablePort(address string, preferred int, exclude ...int) (int, error) {
	for range 10 {
		listener, err := net.Listen("tcp4", net.JoinHostPort(address, strconv.Itoa(preferred)))
		preferred = 0
		if err != nil {
			continue
		}
		port := listener.Addr().(*net.TCPAddr).Port
		listener.Close()
		if port >= 1024 && !slices.Contains(exclude, port) {
			return port, nil
		}
	}
	return 0, errors.New("no free port for Filo")
}

func (p layout) next(old receipt, selected []string, opts options) (receipt, error) {
	rev, modified := service.BuildIdentity()
	r := receipt{Schema: 1, UID: localuser.UID(), Data: p.data, Config: p.config, Revision: rev, Modified: modified,
		Installed: opts.Action != "uninstall", Clients: selected, Bind: old.Bind, Port: old.Port, Worker: old.Worker, Bridge: old.Bridge, Files: map[string]string{}}
	r.Transport = old.Transport
	if opts.Transport != "" {
		r.Transport = opts.Transport
	}
	if r.Transport == "" {
		r.Transport = "ip"
	}
	if r.Transport != "ip" && r.Transport != "tailcat" && r.Transport != "both" {
		return r, errors.New("invalid transport")
	}
	if r.Bind == "" {
		r.Bind = "0.0.0.0"
	}
	if opts.Bind != "" {
		r.Bind = opts.Bind
	}
	if r.Transport == "tailcat" {
		r.Bind = "127.0.0.1"
	}
	if opts.Port != 0 {
		r.Port = opts.Port
	}
	if r.Port == 0 {
		r.Port = 7435
	}
	var err error
	if r.Worker == 0 {
		r.Worker, err = availablePort("127.0.0.1", 7437, r.Port, 7438)
		if err != nil {
			return r, err
		}
	}
	if r.Bridge == 0 {
		r.Bridge, err = availablePort("127.0.0.1", 7438, r.Port, r.Worker, 7437)
		if err != nil {
			return r, err
		}
	}
	if !r.validNetwork() {
		return r, errors.New("invalid bind or conflicting service ports")
	}
	return r, nil
}

func (c *changes) credential(slot, path string, enabled bool) (string, error) {
	if !enabled {
		return "", c.manage(slot, path, nil, 0)
	}
	if err := c.paths.check(path, false); err != nil {
		return "", err
	}
	file, err := readFile(path, 128)
	if err != nil {
		return "", err
	}
	if file.data == nil {
		if slot == "token" && c.owned[slot] != "" {
			return "", errors.New("pairing token is missing, refused to silently replace it")
		}
		var key [32]byte
		if _, err = rand.Read(key[:]); err != nil {
			return "", err
		}
		file.data = []byte(hex.EncodeToString(key[:]))
		clear(key[:])
	}
	value := strings.TrimSpace(string(file.data))
	if !filePattern.MatchString(value) {
		return "", errors.New("invalid service credential")
	}
	return value, c.manage(slot, path, file.data, 0600)
}

func (c *changes) settings(r receipt, keep bool) error {
	p := c.paths
	// The running gateway creates this credential after the installer commits.
	// Retire it in the same rollback journal as the token on an explicit purge.
	if !keep && c.owned["token"] != "" {
		path := filepath.Join(p.gateway, "tailcat.json")
		if err := p.check(path, false); err != nil {
			return err
		}
		before, err := readFile(path, 1024)
		if err != nil {
			return err
		}
		if before.data != nil {
			if _, err := tunnel.Address(p.gateway); err != nil {
				return err
			}
			if err := c.append(change{path: path, before: before}); err != nil {
				return err
			}
		}
	}
	workerPath := filepath.Join(p.root, "token")
	public, err := c.credential("token", filepath.Join(p.gateway, "token"), keep)
	if err != nil {
		return err
	}
	worker, err := c.credential("worker-key", workerPath, keep)
	if err != nil {
		return err
	}
	claude, err := c.credential("claude-key", filepath.Join(p.root, "claude-mod-token"), keep && (slices.Contains(r.Clients, "claude-code") || slices.Contains(r.Clients, "claude-desktop")))
	if err != nil {
		return err
	}
	if keep && (worker == public || claude == worker || claude == public) {
		return errors.New("separate credentials required")
	}
	var publicData, privateData []byte
	if keep {
		sources := nativeSources(r.Clients)
		publicData = encoded(map[string]any{"desktopSid": r.UID, "transport": r.Transport, "bind": r.Bind, "port": r.Port, "sources": sources, "workerUrl": "http://127.0.0.1:" + strconv.Itoa(r.Worker), "workerTokenPath": workerPath, "claudeBridgePort": r.Bridge})
		privateData = encoded(map[string]any{"desktopSid": r.UID, "bind": "127.0.0.1", "port": r.Worker, "sources": sources, "appServerUrl": "", "allowOfflineDesktop": true, "claudeBridgePort": r.Bridge})
	}
	if err = c.manage("public-config", filepath.Join(p.gateway, "config.json"), publicData, 0600); err != nil {
		return err
	}
	return c.manage("worker-config", filepath.Join(p.root, "config.json"), privateData, 0600)
}

func (p layout) plan(before receipt, old snapshot, after *receipt, opts options) (changes, error) {
	c := changes{paths: p, owned: maps.Clone(before.Files), managed: after.Files}
	keep := after.Installed || opts.Keep
	if err := c.settings(*after, keep); err != nil {
		return c, err
	}
	if err := c.plugins(&before, after); err != nil {
		return c, err
	}
	var payload, worker, public []byte
	if after.Installed {
		self, err := os.Open("/proc/self/exe")
		if err != nil {
			return c, err
		}
		image, err := readOpened(self, maxPayload)
		self.Close()
		if err != nil {
			return c, err
		}
		payload = image.data
		worker, public = p.unit(true), p.unit(false)
	}
	for _, item := range []struct {
		slot, path string
		data       []byte
		mode       os.FileMode
	}{
		{"binary", p.binary, payload, 0700}, {"worker", filepath.Join(p.units, workerUnit), worker, 0600}, {"service", filepath.Join(p.units, serviceUnit), public, 0600},
	} {
		if err := c.manage(item.slot, item.path, item.data, item.mode); err != nil {
			return c, err
		}
	}
	if err := c.codexDesktop(slices.Contains(after.Clients, "codex-desktop") && after.Installed, payload); err != nil {
		return c, err
	}
	if len(c.owned) > 0 {
		return c, errors.New("unknown managed components, existing files preserved")
	}
	next := snapshot{}
	if keep {
		next = snapshot{encoded(after), 0600}
	}
	err := c.append(change{p.receipt, old, next, false})
	return c, err
}

// The private setup directory also serializes the desktop settings page,
// command-line installer and upgrades from an installed binary.
func (p layout) lock() (*os.File, error) {
	if err := p.check(p.receipt, true); err != nil {
		return nil, err
	}
	for _, dir := range []string{p.root, p.state} {
		if !localuser.PrivateDir(dir) {
			return nil, fmt.Errorf("requires a private directory (%s)", filepath.Base(dir))
		}
	}
	fd, err := unix.Open(filepath.Join(p.state, "install.lock"), unix.O_NOFOLLOW|unix.O_RDWR|unix.O_CLOEXEC|unix.O_CREAT, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		unix.Close(fd)
		return nil, errors.New("another Filo setup is in progress")
	}
	return os.NewFile(uintptr(fd), "install.lock"), nil
}
