package service

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/protocol"
)

func catalogModels(tag string) []protocol.Model {
	return []protocol.Model{{ID: tag, Name: protocol.Text(tag)}}
}

func TestModelCatalogCacheServesFreshWithoutRefetch(t *testing.T) {
	var calls atomic.Int32
	cache := newModelCatalogCache(time.Minute,
		func(context.Context) ([]protocol.Model, error) {
			calls.Add(1)
			return catalogModels("one"), nil
		},
		func() any { return "host-a" })
	for i := 0; i < 5; i++ {
		models, err := cache.get(context.Background())
		if err != nil || len(models) != 1 || models[0].ID != "one" {
			t.Fatalf("models=%+v err=%v", models, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("fetch calls = %d, want 1", calls.Load())
	}
}

func TestModelCatalogCacheServesStaleAndRefreshesInBackground(t *testing.T) {
	var calls atomic.Int32
	cache := newModelCatalogCache(20*time.Millisecond,
		func(context.Context) ([]protocol.Model, error) {
			if calls.Add(1) == 1 {
				return catalogModels("stale"), nil
			}
			return catalogModels("fresh"), nil
		},
		func() any { return "host-a" })
	if models, err := cache.get(context.Background()); err != nil || models[0].ID != "stale" {
		t.Fatalf("cold models=%+v err=%v", models, err)
	}
	time.Sleep(40 * time.Millisecond)
	start := time.Now()
	models, err := cache.get(context.Background())
	if err != nil {
		t.Fatalf("stale read: %v", err)
	}
	if models[0].ID != "stale" {
		t.Fatalf("stale read served %+v, want the previous catalog", models)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("stale read waited %v for the refresh", elapsed)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		models, err = cache.get(context.Background())
		if err == nil && models[0].ID == "fresh" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("background refresh never replaced the entry")
}

func TestModelCatalogCacheInvalidatesOnHostChange(t *testing.T) {
	var host atomic.Value
	host.Store("host-a")
	var calls atomic.Int32
	cache := newModelCatalogCache(time.Minute,
		func(context.Context) ([]protocol.Model, error) {
			n := calls.Add(1)
			return catalogModels(string(rune('0' + n))), nil
		},
		func() any { return host.Load() })
	models, err := cache.get(context.Background())
	if err != nil || models[0].ID != "1" {
		t.Fatalf("first host models=%+v err=%v", models, err)
	}
	host.Store("host-b")
	models, err = cache.get(context.Background())
	if err != nil || models[0].ID != "2" {
		t.Fatalf("swapped host served stale entry %+v err=%v", models, err)
	}
	if calls.Load() != 2 {
		t.Fatalf("fetch calls = %d, want 2", calls.Load())
	}
	// The swap dropped the old entry: undoing it must refetch cold, never
	// resurrect the first host's catalog.
	host.Store("host-a")
	models, err = cache.get(context.Background())
	if err != nil || models[0].ID != "3" {
		t.Fatalf("undone swap served %+v err=%v", models, err)
	}
	if calls.Load() != 3 {
		t.Fatalf("fetch calls = %d, want 3", calls.Load())
	}
}

func TestModelCatalogCacheSingleFlightsColdReaders(t *testing.T) {
	var calls atomic.Int32
	cache := newModelCatalogCache(time.Minute,
		func(ctx context.Context) ([]protocol.Model, error) {
			calls.Add(1)
			select {
			case <-time.After(100 * time.Millisecond):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return catalogModels("shared"), nil
		},
		func() any { return "host-a" })
	var start sync.WaitGroup
	start.Add(1)
	var readers sync.WaitGroup
	var failures atomic.Int32
	for i := 0; i < 8; i++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			start.Wait()
			models, err := cache.get(context.Background())
			if err != nil || len(models) != 1 || models[0].ID != "shared" {
				failures.Add(1)
			}
		}()
	}
	start.Done()
	readers.Wait()
	if failures.Load() != 0 {
		t.Fatalf("%d cold readers failed", failures.Load())
	}
	if calls.Load() != 1 {
		t.Fatalf("fetch calls = %d, want 1", calls.Load())
	}
}

func TestModelCatalogCacheDoesNotCacheErrors(t *testing.T) {
	var calls atomic.Int32
	cache := newModelCatalogCache(time.Minute,
		func(context.Context) ([]protocol.Model, error) {
			if calls.Add(1) == 1 {
				return nil, context.DeadlineExceeded
			}
			return catalogModels("recovered"), nil
		},
		func() any { return "host-a" })
	if _, err := cache.get(context.Background()); err == nil {
		t.Fatal("cold fetch admitted a failed read")
	}
	models, err := cache.get(context.Background())
	if err != nil || models[0].ID != "recovered" {
		t.Fatalf("retry after failure models=%+v err=%v", models, err)
	}
}
