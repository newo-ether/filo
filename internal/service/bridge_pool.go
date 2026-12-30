package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

type nativeHost struct {
	pipe, storeID, sessionID, profile string
	servicePID                        uint32
	terminalPeer                      *openCodeTerminalPeer
	permissionCatalog                 *protocol.PermissionCatalog
	key                               []byte
}

func (h nativeHost) call(ctx context.Context, method string, args, out any) error {
	return bridgeCall(ctx, h.dial, h.pipe, h.key, map[string]any{"storeId": h.storeID, "op": method, "request": args}, out)
}

type bridgePool struct{ dir, source string }

func localPool(source string) *bridgePool {
	return &bridgePool{filepath.Join(localDataDir(), "Filo", "providers"), source}
}

var hostSuffix = regexp.MustCompile("^[1-9][0-9]{0,9}-[0-9a-f]{24}$")
var hostStore = regexp.MustCompile("^[0-9a-f]{64}$")

func bridgePID(source, id string) (uint32, bool) {
	suffix, ok := strings.CutPrefix(id, source+"-")
	if !ok || !hostSuffix.MatchString(suffix) {
		return 0, false
	}
	before, _, _ := strings.Cut(suffix, "-")
	pid, err := strconv.ParseUint(before, 10, 32)
	return uint32(pid), err == nil && pid != 0
}

func (p *bridgePool) store(name string) (string, bool) {
	f, err := openProfileFile(filepath.Join(p.dir, name))
	if err != nil {
		return "", false
	}
	defer f.Close()
	var record struct{ StoreID string }
	data, err := io.ReadAll(io.LimitReader(f, 513))
	if err != nil || len(data) > 512 || json.Unmarshal(data, &record) != nil || !hostStore.MatchString(record.StoreID) {
		return "", false
	}
	return record.StoreID, true
}

func (p *bridgePool) readHost(name string, key []byte, fingerprint string) (nativeHost, bool) {
	id := strings.TrimSuffix(name, ".host")
	pid, ok := bridgePID(p.source, id)
	if !ok {
		return nativeHost{}, false
	}
	var terminal *openCodeTerminalPeer
	if p.source == "opencode" {
		terminal = normalTerminalPeer(pid)
		if terminal == nil {
			return nativeHost{}, false
		}
	} else if !nativeProcessRunning(pid) {
		return nativeHost{}, false
	}
	store, ok := p.store(name)
	if !ok {
		return nativeHost{}, false
	}
	h := nativeHost{pipe: "filo-" + id + "-" + fingerprint, storeID: store, key: key, terminalPeer: terminal}
	if p.source == serviceHarnessID {
		if pid == 0 || !serviceStoreMatches(p.dir, h.storeID) {
			return nativeHost{}, false
		}
		h.servicePID = pid
	}
	return h, true
}

// Same-profile clients can share history. A dead registration is not evidence
// of a live host. Neither the pipe name nor a credential comes from the phone.
func (p *bridgePool) hosts(ctx context.Context) ([]nativeHost, string, error) {
	key, err := readBridgeKey(filepath.Join(p.dir, p.source+".key"))
	if err != nil {
		return nil, "", err
	}
	hash := sha256.Sum256(key)
	fingerprint := hex.EncodeToString(hash[:])
	files, err := os.ReadDir(p.dir)
	if err != nil {
		return nil, "", sourceUnsupported()
	}
	var candidates []nativeHost
	for _, e := range files {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".host") {
			continue
		}
		h, valid := p.readHost(e.Name(), key, fingerprint)
		if !valid {
			continue
		}
		if len(candidates) == maxLiveHosts {
			return nil, "", sourceUnsupported()
		}
		candidates = append(candidates, h)
	}
	return liveHosts(ctx, p.source, fingerprint, candidates)
}

const maxLiveHosts = 32

// Resolve only current registrations. Recheck the owner on every operation,
// including discovery and reads after a native terminal switches sessions.
func liveHosts(ctx context.Context, source, fingerprint string, candidates []nativeHost) ([]nativeHost, string, error) {
	bounded, cancel := context.WithTimeout(ctx, 650*time.Millisecond)
	defer cancel()
	result := make(chan nativeHost, len(candidates))
	for _, h := range candidates {
		go func() {
			var info struct {
				Version           int
				SessionID         string
				Profile           string
				PermissionCatalog *protocol.PermissionCatalog
			}
			if err := h.call(bounded, "info", nil, &info); err != nil || info.Version != 1 || h.servicePID != 0 && info.Profile != "web" {
				result <- nativeHost{}
				return
			}
			h.sessionID, h.profile = info.SessionID, info.Profile
			h.permissionCatalog = info.PermissionCatalog
			result <- h
		}()
	}
	var hosts []nativeHost
	for range candidates {
		select {
		case h := <-result:
			if h.pipe != "" {
				hosts = append(hosts, h)
			}
		case <-ctx.Done():
			return nil, "", ctx.Err()
		}
	}
	// A configured live-only source can legitimately have no owner.
	// Failed calls to registered processes must still surface as failures.
	if len(candidates) == 0 && sourceProfiles[source].origin == "cli" {
		return nil, "", protocol.ErrSessionGone
	}
	if len(hosts) == 0 {
		return nil, "", sourceUnsupported()
	}
	sort.Slice(hosts, func(i, j int) bool {
		// Prefer the native app only when no instance already owns the session.
		if source == "deepseek-desktop" && (hosts[i].profile == "desktop") != (hosts[j].profile == "desktop") {
			return hosts[i].profile == "desktop"
		}
		return hosts[i].pipe < hosts[j].pipe
	})
	parts := []string{source, fingerprint}
	for _, h := range hosts {
		parts = append(parts, h.storeID, h.pipe, h.sessionID)
		if h.terminalPeer != nil {
			parts = append(parts, h.terminalPeer.identity())
		}
	}
	scope := providerIdentity(parts...)
	if expected := protocol.NativeScopeID(ctx); expected != "" && expected != scope {
		return nil, "", sourceAccessChanged()
	}
	return hosts, scope, nil
}
