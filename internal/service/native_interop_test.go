package service

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/newo-ether/filo/internal/uploads"
)

// TestNativeInteropServer connects the Android production client to one
// explicitly selected lab owner through a real private worker and public
// encrypted transport. Both tokens are per-run. No endpoint or credential is
// printed. The caller supplies a new rendezvous file in a private directory.
func TestNativeInteropServer(t *testing.T) {
	path := os.Getenv("FILO_TEST_INTEROP_FILE")
	id := os.Getenv("FILO_TEST_NATIVE_SOURCE")
	if path == "" || id == "" || os.Getenv("FILO_TEST_NATIVE_DISPOSABLE") != "1" {
		t.Skip("isolated native profile required")
	}
	var adapter Adapter
	if id == claudeCodeSource {
		adapter = claudeInteropAdapter(t, path)
	} else {
		if sourceProfiles[id].open == nil {
			t.Fatal("expected a snapshot provider")
		}
		adapter = providerAdapter(id, t.TempDir(), nil)
	}
	var store *uploads.Store
	if id == "agora-desktop" {
		key := os.Getenv("FILO_TEST_AGORA_KEY_PATH")
		if os.Getenv("FILO_TEST_NATIVE_BRANCHES") == "1" {
			dir := filepath.Dir(path)
			if !filepath.IsAbs(dir) || !strings.HasPrefix(filepath.Base(dir), "agora-composer-") ||
				key != filepath.Join(dir, "filo-remote.key") {
				t.Fatal("expected an isolated Agora branch fixture")
			}
			var err error
			store, err = uploads.New(filepath.Join(dir, "uploads"))
			if err != nil {
				t.Fatal(err)
			}
		}
		if key != "" {
			adapter.Sessions.(*providerSurface).snapshotProvider.(*agoraProvider).keyPath = key
		}
	}
	secret, public := entryTestToken(t), entryTestToken(t)
	private := newTestServer(t, ServerOptions{Identity: &ServiceIdentity{SessionMode: "standalone"}, Token: secret, Adapters: []Adapter{adapter}})
	worker, err := NewUserWorker(private.URL, StaticUserWorkerToken(secret), nil, "", DefaultUserWorkerTimeouts)
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	gateway, err := NewPublicServer(ServerOptions{Token: public, Adapters: gatewaySourceAdapters([]string{id}, worker, func(string, string) {}, Adapter{}, store)})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(gateway)
	defer s.Close()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(s.URL + "\n" + public + "\n")
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	// Readers with read-only access to the credential file may signal
	// completion separately. Cleanup stays with its owner either way.
	for end := time.Now().Add(210 * time.Second); time.Now().Before(end); {
		if _, err = os.Stat(path); os.IsNotExist(err) {
			return
		}
		if info, statErr := os.Lstat(path + ".done"); statErr == nil && info.Mode().IsRegular() && info.Size() == 0 {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatal("interop reader did not finish")
}
