package linuxinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/newo-ether/filo/internal/localuser"
	"github.com/newo-ether/filo/internal/service"
)

const serviceUnit = "filo.service"
const workerUnit = "filo-worker.service"

func quoted(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(s) + `"`
}

func (p layout) unit(worker bool) []byte {
	description, role, dir := "encrypted Remote gateway", "system-service", p.gateway
	relation := "Wants=" + workerUnit + "\nAfter=" + workerUnit + "\n"
	if worker {
		description, role, dir = "native session adapter", "standalone", p.root
		relation = "PartOf=" + serviceUnit + "\n"
	}
	var env strings.Builder
	for _, key := range []string{"HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "DSH_HOME", "OPENCODE_CONFIG_DIR"} {
		if v := os.Getenv(key); filepath.IsAbs(v) {
			fmt.Fprintf(&env, "Environment=%s\n", quoted(key+"="+v))
		}
	}
	// A desktop owner, accepted turn or external CLI must outlive this
	// adapter. Filo stops its two own main processes independently.
	return fmt.Appendf(nil, `[Unit]
Description=Filo %s
%s
[Service]
Type=exec
UMask=0077
WorkingDirectory=%%h
%sExecStart=:%s %s %s
Restart=on-failure
RestartSec=2s
KillMode=process
TimeoutStopSec=12

[Install]
WantedBy=default.target
`, description, relation, env.String(), quoted(p.binary), role, quoted(dir))
}

// systemctl is never invoked through a shell. It manages only these
// user's two units, never a system service or an application process.
type manager interface {
	run(...string) (string, error)
}
type systemd struct{}

func (systemd) run(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", append([]string{"--user", "--no-pager", "--no-ask-password"}, args...)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "SYSTEMD_COLORS=0", "SYSTEMD_PAGER=cat")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("user service manager failed to %s Filo", args[0])
	}
	return strings.TrimSpace(string(out)), nil
}

func state(m manager, unit string) (string, error) {
	return m.run("show", "--property=ActiveState", "--value", unit)
}

func (p layout) verifyUnits(m manager, installed bool) error {
	if _, err := m.run("show", "--property=Version", "--value"); err != nil {
		return errors.New("a running systemd user session is required")
	}
	for _, unit := range []string{workerUnit, serviceUnit} {
		body, err := m.run("show", "--property=FragmentPath,LoadState,DropInPaths", unit)
		if err != nil {
			return err
		}
		var path, dropins, load string
		for _, line := range strings.Split(body, "\n") {
			key, value, _ := strings.Cut(line, "=")
			switch key {
			case "FragmentPath":
				path = value
			case "LoadState":
				load = value
			case "DropInPaths":
				dropins = value
			}
		}
		if dropins != "" || load == "masked" || path != "" && (!installed || filepath.Clean(path) != filepath.Join(p.units, unit)) {
			return errors.New("a different user service or override already owns the Filo unit name")
		}
	}
	return nil
}

func running(m manager) bool {
	for _, unit := range []string{serviceUnit, workerUnit} {
		status, err := state(m, unit)
		if err != nil || status != "active" {
			return false
		}
	}
	return true
}

func stop(m manager) error {
	for _, unit := range []string{serviceUnit, workerUnit} {
		active, err := state(m, unit)
		if err != nil {
			return err
		}
		if active != "inactive" && active != "failed" {
			if _, err = m.run("stop", unit); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p layout) start(m manager, r receipt) error {
	if _, err := m.run("reset-failed", workerUnit, serviceUnit); err != nil {
		// Only failed units are always loaded. Starting a clean install can
		// legitimately have no failure latch to clear.
		if err = p.verifyUnits(m, true); err != nil {
			return err
		}
	}
	if _, err := m.run("start", workerUnit, serviceUnit); err != nil {
		return err
	}
	end := time.Now().Add(25 * time.Second)
	for time.Now().Before(end) {
		if running(m) && p.healthy(r) {
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return errors.New("Filo did not pass worker and encrypted gateway health checks")
}

func (p layout) healthy(r receipt) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	worker := fmt.Sprintf("http://127.0.0.1:%d/v1/info?sourceCatalog=2", r.Worker)
	req, err := http.NewRequestWithContext(ctx, "GET", worker, nil)
	if err != nil {
		return false
	}
	key, err := readFile(filepath.Join(p.root, "token"), 128)
	if err != nil || key.data == nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(key.data)))
	// Never give a loopback secret to an unrelated process after a port
	// conflict. Validate the PID of the actual worker and its executable.
	lease, err := readFile(filepath.Join(p.root, "gateway.pid"), 32)
	if err != nil {
		return false
	}
	pid, err := strconv.ParseUint(strings.TrimSpace(string(lease.data)), 10, 32)
	if err != nil || localuser.Image(uint32(pid)) != p.binary {
		return false
	}
	transport := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, e := new(net.Dialer).DialContext(ctx, "tcp4", addr)
		if e != nil {
			return nil, e
		}
		if !service.PrivateWorkerPeer(c, uint32(pid)) {
			c.Close()
			return nil, errors.New("unverified worker peer")
		}
		return c, nil
	}}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	response.Body.Close()
	if err != nil || response.StatusCode != 200 || !r.matches(body, "helper") {
		return false
	}
	address := r.Bind
	if address == "0.0.0.0" {
		address = "127.0.0.1"
	}
	var output bytes.Buffer
	return service.RunRequest([]string{"--url", "http://" + net.JoinHostPort(address, strconv.Itoa(r.Port)), "--token-file", filepath.Join(p.gateway, "token"), "--timeout", "7s", "--path", "/v1/info?sourceCatalog=2"}, &output, io.Discard) == 0 && r.matches(output.Bytes(), "gateway")
}

type source struct{ ID string }

func (r receipt) matches(data []byte, component string) bool {
	var view struct {
		Build             struct{ Component, Revision string }
		Sources, Adapters []source
	}
	if json.Unmarshal(data, &view) != nil || view.Build.Component != component || view.Build.Revision != r.Revision {
		return false
	}
	entries := view.Sources
	if len(entries) == 0 {
		entries = view.Adapters
	}
	ids := []string{}
	for _, row := range entries {
		ids = append(ids, row.ID)
	}
	return slices.Equal(ids, nativeSources(r.Clients))
}
