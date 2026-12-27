package service

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"path/filepath"

	"github.com/newo-ether/filo/internal/protocol"
)

const serviceHarnessID = "deepseek-service"

func serviceHarnessCapabilities() protocol.AdapterCapabilities {
	c := harnessCapabilities()
	// Native session controls only. Service-account filesystem access is never a file-transfer API.
	c.Uploads = false
	return c
}

func servicePlaceholder(id string) Adapter {
	profile := sourceProfiles[id]
	return Adapter{ID: id, Family: profile.family, Origin: profile.origin,
		NativeScopeID: providerIdentity(id, "no-worker"),
		Status:        func() AdapterStatus { return sourceStatus("unavailable", "system_only") }}
}
func openServiceHarness(directory string) snapshotProvider {
	return &harnessProvider{pool: &bridgePool{dir: filepath.Join(directory, "dsh"), source: serviceHarnessID}}
}

// Pin the protected installer receipt, not a client-supplied path or an untrusted host record.
func serviceStoreMatches(dir, storeID string) bool {
	file, err := openProfileFile(filepath.Join(dir, ".filo-components.json"))
	if err != nil {
		return false
	}
	defer file.Close()
	var r struct {
		Schema            int
		Owner, Sid, Store string
	}
	b, err := io.ReadAll(io.LimitReader(file, 8193))
	return err == nil && len(b) <= 8192 && json.Unmarshal(b, &r) == nil && r.Schema == 1 && r.Owner == "filo-service-dsh" && r.Sid == "S-1-5-18" && hostStore.MatchString(storeID) && r.Store == storeID
}

func (h nativeHost) dial(ctx context.Context, name string) (net.Conn, error) {
	conn, err := dialNativePipe(ctx, name)
	if err != nil {
		return nil, err
	}
	if h.servicePID != 0 && !isHarnessServicePipe(conn, h.servicePID) {
		conn.Close()
		return nil, sourceUnsupported()
	}
	return conn, nil
}
