package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/newo-ether/filo/internal/protocol"
)

const (
	elevatedTerminalID = "opencode-admin"
	terminalHintsPath  = "/v1/private/opencode-registrations"
	maxTerminalHints   = 2 * maxLiveHosts
)

func elevatedTerminalCapabilities() protocol.AdapterCapabilities {
	c := terminalCapabilities()
	// Native actions only. Never let an SSH prompt confer a gateway filesystem grant.
	c.Uploads = false
	return c
}

// A registration is only a hint. The ordinary worker reads its own profile.
// It cannot supply paths, addresses, executable names, secrets or actions.
type terminalHint struct {
	ID    string `json:"id"`
	Store string `json:"store"`
}

func terminalHints(p *bridgePool) ([]terminalHint, error) {
	processes, err := terminalProcessIDs()
	if err != nil {
		return nil, sourceUnsupported()
	}
	hints := make([]terminalHint, 0)
	if len(processes) == 0 {
		return hints, nil
	}
	entries, err := os.ReadDir(p.dir)
	if err != nil {
		return nil, sourceUnsupported()
	}
	for _, entry := range entries {
		name := entry.Name()
		id, ok := strings.CutSuffix(name, ".host")
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		pid, ok := bridgePID("opencode", id)
		if !ok || !processes[pid] {
			continue
		}
		store, ok := p.store(name)
		if !ok {
			continue
		}
		if len(hints) == maxTerminalHints {
			return nil, sourceUnsupported()
		}
		hints = append(hints, terminalHint{id, store})
	}
	return hints, nil
}

type elevatedTerminals struct {
	dir, sid string
	worker   *UserWorker
}

func (p *elevatedTerminals) hosts(ctx context.Context) ([]nativeHost, string, error) {
	if p.worker == nil || !systemServiceSIDPattern.MatchString(p.sid) || !systemTerminalGateway() {
		return nil, "", sourceUnsupported()
	}
	key, err := readBridgeKey(filepath.Join(p.dir, elevatedTerminalID+".key"))
	if err != nil {
		return nil, "", err
	}
	body, err := p.worker.call(ctx, terminalHintsPath, nil)
	if err != nil {
		return nil, "", err
	}
	var hints []terminalHint
	if len(body) > 16384 || json.Unmarshal(body, &hints) != nil || hints == nil || len(hints) > maxTerminalHints {
		return nil, "", sourceUnsupported()
	}
	fingerprint := sha256.Sum256(key)
	hash := hex.EncodeToString(fingerprint[:])
	candidates, err := admitTerminalHints(hints, p.sid, key, hash, elevatedTerminalBirth)
	if err != nil {
		return nil, "", err
	}
	return liveHosts(ctx, elevatedTerminalID, hash, candidates)
}

type elevatedTerminalPeer struct {
	pid   uint32
	sid   string
	birth uint64
}

func (p *elevatedTerminalPeer) identity() string {
	return providerIdentity(p.sid, strconv.FormatUint(uint64(p.pid), 10), strconv.FormatUint(p.birth, 10))
}

type terminalBirthCheck func(uint32, string) (uint64, bool)

func admitTerminalHints(hints []terminalHint, sid string, key []byte, hash string, check terminalBirthCheck) ([]nativeHost, error) {
	var candidates []nativeHost
	seen := map[string]bool{}
	for _, hint := range hints {
		pid, ok := bridgePID("opencode", hint.ID)
		if !ok || !hostStore.MatchString(hint.Store) || seen[hint.ID] {
			return nil, sourceUnsupported()
		}
		seen[hint.ID] = true
		birth, ok := check(pid, sid)
		if !ok || birth == 0 {
			continue
		}
		if len(candidates) == maxLiveHosts {
			return nil, sourceUnsupported()
		}
		candidates = append(candidates, nativeHost{
			pipe: "filo-" + hint.ID + "-" + hash, storeID: hint.Store, key: key,
			terminalPeer: &elevatedTerminalPeer{pid, sid, birth},
		})
	}
	return candidates, nil
}

// Pin the peer again after opening the anonymous pipe and before writing even
// the authentication handshake. A stale PID, changed owner or recycled terminal fails closed.
func (p *elevatedTerminalPeer) matches(pid uint32, check terminalBirthCheck) bool {
	if pid == 0 || pid != p.pid {
		return false
	}
	birth, ok := check(pid, p.sid)
	return ok && birth != 0 && birth == p.birth
}

func (h nativeHost) dial(ctx context.Context, name string) (net.Conn, error) {
	conn, err := dialNativePipe(ctx, name)
	if err != nil {
		return nil, err
	}
	if (h.servicePID != 0 && !isHarnessServicePipe(conn, h.servicePID)) ||
		(h.terminalPeer != nil && !h.terminalPeer.accept(conn)) {
		conn.Close()
		return nil, sourceUnsupported()
	}
	return conn, nil
}
