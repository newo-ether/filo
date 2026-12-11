package service

import (
	"context"
	"sync"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

// modelCatalogCache serves the native model catalog with stale-while-revalidate
// semantics. The catalog changes rarely, yet every model-menu open on a phone
// pays one full native round trip without a cache, and the client only expands
// its menu after that read returns. A fresh entry answers immediately; an
// expired entry also answers immediately and refreshes in the background, so a
// slow native read never gates the client. Exactly one fetch runs at a time:
// cold callers wait on it, and a background refresh replaces the entry when it
// lands.
//
// host names the transport an entry was read through. When the identity changes
// (a transport swap or loss) the entry stops matching, so the next read is cold
// and the cache invalidates itself on transport switch. Entries are never
// served across a host change, and errors are never cached.
type modelCatalogCache struct {
	ttl   time.Duration
	fetch func(ctx context.Context) ([]protocol.Model, error)
	host  func() any

	mu       sync.Mutex
	entry    *modelCatalogEntry
	inflight chan struct{}
}

type modelCatalogEntry struct {
	models  []protocol.Model
	fetched time.Time
	host    any
}

// modelCatalogRefreshTimeout bounds one background refresh. The native reads
// behind fetch impose their own deadlines; this only catches a hung socket.
const modelCatalogRefreshTimeout = 30 * time.Second

func newModelCatalogCache(ttl time.Duration,
	fetch func(ctx context.Context) ([]protocol.Model, error), host func() any) *modelCatalogCache {
	return &modelCatalogCache{ttl: ttl, fetch: fetch, host: host}
}

// get returns the catalog. A cold read blocks on one native fetch shared by all
// waiting callers; a stale read returns the last catalog and starts a detached
// background refresh.
func (c *modelCatalogCache) get(ctx context.Context) ([]protocol.Model, error) {
	for {
		c.mu.Lock()
		host := c.host()
		if entry := c.entry; entry != nil && entry.host == host {
			models := entry.models
			fresh := time.Since(entry.fetched) < c.ttl
			if !fresh {
				c.startRefreshLocked(host)
			}
			c.mu.Unlock()
			return models, nil
		}
		if wait := c.inflight; wait != nil {
			c.mu.Unlock()
			select {
			case <-wait:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			continue
		}
		wait := make(chan struct{})
		c.inflight = wait
		c.mu.Unlock()
		models, err := c.fetch(ctx)
		c.store(models, err, host)
		close(wait)
		if err != nil {
			return nil, err
		}
		// The loop rechecks: the entry just stored matches host unless a swap
		// landed mid-fetch, in which case this caller retries cold.
	}
}

// startRefreshLocked launches one detached background refresh when none runs.
// Callers hold c.mu.
func (c *modelCatalogCache) startRefreshLocked(host any) {
	if c.inflight != nil {
		return
	}
	wait := make(chan struct{})
	c.inflight = wait
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), modelCatalogRefreshTimeout)
		models, err := c.fetch(ctx)
		cancel()
		c.store(models, err, host)
		close(wait)
	}()
}

func (c *modelCatalogCache) store(models []protocol.Model, err error, host any) {
	c.mu.Lock()
	if err == nil {
		c.entry = &modelCatalogEntry{models: models, fetched: time.Now(), host: host}
	}
	c.inflight = nil
	c.mu.Unlock()
}
