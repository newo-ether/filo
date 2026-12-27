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

func (p *bridgePool) readHost(name string, key []byte, fingerprint string) (nativeHost, bool) {
	id := strings.TrimSuffix(name, ".host")
	if !strings.HasPrefix(id, p.source+"-") || !hostSuffix.MatchString(strings.TrimPrefix(id, p.source+"-")) {
		return nativeHost{}, false
	}
	pid, err := strconv.ParseUint(strings.SplitN(strings.TrimPrefix(id, p.source+"-"), "-", 2)[0], 10, 32)
	if err != nil || !nativeProcessRunning(uint32(pid)) {
		return nativeHost{}, false
	}
	f, err := openProfileFile(filepath.Join(p.dir, name))
	if err != nil {
		return nativeHost{}, false
	}
	defer f.Close()
	var record struct{ StoreID string }
	data, err := io.ReadAll(io.LimitReader(f, 513))
	if err != nil || len(data) > 512 || json.Unmarshal(data, &record) != nil || !hostStore.MatchString(record.StoreID) {
		return nativeHost{}, false
	}
	h := nativeHost{pipe: "filo-" + id + "-" + fingerprint, storeID: record.StoreID, key: key}
	if p.source == serviceHarnessID {
		if pid == 0 || !serviceStoreMatches(p.dir, h.storeID) {
			return nativeHost{}, false
		}
		h.servicePID = uint32(pid)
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
	bounded, cancel := context.WithTimeout(ctx, 650*time.Millisecond)
	defer cancel()
	result := make(chan nativeHost, 32)
	var count int
	for _, e := range files {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".host") {
			continue
		}
		h, valid := p.readHost(e.Name(), key, fingerprint)
		if !valid {
			continue
		}
		if count == cap(result) {
			return nil, "", sourceUnsupported()
		}
		count++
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
	for range count {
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
	if count == 0 && sourceProfiles[p.source].origin == "cli" {
		return nil, "", protocol.ErrSessionGone
	}
	if len(hosts) == 0 {
		return nil, "", sourceUnsupported()
	}
	sort.Slice(hosts, func(i, j int) bool {
		// Prefer the native app only when no instance already owns the session.
		if p.source == "deepseek-desktop" && (hosts[i].profile == "desktop") != (hosts[j].profile == "desktop") {
			return hosts[i].profile == "desktop"
		}
		return hosts[i].pipe < hosts[j].pipe
	})
	parts := []string{p.source, fingerprint}
	for _, h := range hosts {
		parts = append(parts, h.storeID, h.pipe, h.sessionID)
	}
	scope := providerIdentity(parts...)
	if expected := protocol.NativeScopeID(ctx); expected != "" && expected != scope {
		return nil, "", sourceAccessChanged()
	}
	return hosts, scope, nil
}
