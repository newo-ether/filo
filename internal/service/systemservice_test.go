package service

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/newo-ether/conch/encryptedhttp"
)

// The desktop IPC gateway is the service the original desktop launches as one
// Windows service account. These tests run the entry function in this process.
// The first pins the gate every malformed private directory stops at, and the
// second pins that an absent original desktop leaves a reachable gateway instead
// of a restart loop, which is what "IPC priority and no desktop control" means
// for the service entry point.

// TestSystemServiceEntryRejectsMalformedPrivateConfigWithoutChangingIt pins the
// first gate of the service: a configuration that cannot be decoded, or one that
// names an unsupported endpoint, stops the service before any port, credential or
// desktop resource is touched, and the file it read stays exactly as it was.
func TestSystemServiceEntryRejectsMalformedPrivateConfigWithoutChangingIt(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, entryConfigName)
	for _, content := range []string{"{", `{"bind":"192.168.1.2","port":7435}`} {
		writeEntryFixtureFile(t, path, content)
		var diagnostic strings.Builder
		if code := runSystemService(systemServiceOptions{Directory: directory, Output: io.Discard, Error: &diagnostic}); code != 1 {
			t.Fatalf("a rejected configuration exited with %d", code)
		}
		if !strings.HasPrefix(diagnostic.String(), systemServiceDiagnosticPrefix) {
			t.Fatalf("diagnostic = %q", diagnostic.String())
		}
		assertEntryFixtureFile(t, path, content)
	}
}

// TestSystemServiceGatewayStaysReachableWithoutTheOriginalDesktop pins the
// service contract when the original desktop is absent: the gateway admits its
// endpoint, reports the unavailable private desktop source on one authenticated
// request, keeps answering every later request, and still shuts down on request.
// Neither the private configuration nor the unprepared helper credential is
// rewritten.
func TestSystemServiceGatewayStaysReachableWithoutTheOriginalDesktop(t *testing.T) {
	for _, bind := range []string{"127.0.0.1", "0.0.0.0"} {
		t.Run(bind, func(t *testing.T) { testSystemServiceGatewayWithoutDesktop(t, bind) })
	}
}

func testSystemServiceGatewayWithoutDesktop(t *testing.T, bind string) {
	directory := t.TempDir()
	port := reserveLoopbackPort(t)
	config := Marshal(map[string]any{
		"bind":            bind,
		"port":            port,
		"desktopSid":      "S-1-5-21-1-2-3-1001",
		"workerUrl":       "http://127.0.0.1:1",
		"workerTokenPath": filepath.Join(directory, "not-yet-prepared-token"),
	})
	writeEntryFixtureFile(t, filepath.Join(directory, entryConfigName), string(config))
	writeEntryFixtureFile(t, filepath.Join(directory, entryTokenName), testToken)

	// The unreachable worker credential keeps this gateway away from any real
	// private desktop source on the machine that runs the test.
	var output strings.Builder
	done := make(chan int, 1)
	go func() {
		options := systemServiceOptions{Directory: directory, Output: &output, Error: io.Discard}
		if bind == "0.0.0.0" {
			// Keep the public configuration and routing policy under test. Only
			// the OS socket must stay private on the machine running this suite.
			options.listen = func(network, address string) (net.Listener, error) {
				if network != "tcp" || address != net.JoinHostPort(bind, strconv.Itoa(port)) {
					t.Errorf("gateway requested %s %s", network, address)
				}
				return net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
			}
		}
		done <- runSystemService(options)
	}()

	base := "http://127.0.0.1:" + strconv.Itoa(port)
	headers := authHeaders()
	client := &http.Client{Timeout: time.Second, Transport: &encryptedhttp.Transport{Key: []byte(testToken)}}
	var info map[string]any
	for attempt := 0; attempt < 80; attempt++ {
		// Desktop absence must never terminate the service.
		assertEntryRunning(t, done)
		if record, ok := readEntryInfo(client, base, headers); ok {
			info = record
			if desktopState(record) == "unavailable" {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if desktopState(info) != "unavailable" {
		t.Fatalf("desktop = %v", info["desktop"])
	}
	if message := desktopError(info); !strings.Contains(message, "private_source_unavailable") {
		t.Fatalf("desktop error = %q", message)
	}
	if response := get(t, base+"/v1/info", nil); response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", response.StatusCode)
	} else {
		response.Body.Close()
	}
	if response := get(t, base+"/v1/info", authHeaders()); response.StatusCode != http.StatusUnauthorized {
		response.Body.Close()
		t.Fatalf("plaintext bearer status = %d", response.StatusCode)
	} else {
		response.Body.Close()
	}
	assertEntryRunning(t, done)
	assertEntryFixtureFile(t, filepath.Join(directory, entryConfigName), string(config))

	stopped, stopError := client.Post(base+"/v1/shutdown", "application/json", strings.NewReader("{}"))
	if stopError != nil {
		t.Fatal(stopError)
	}
	if stopped.StatusCode != http.StatusOK {
		t.Fatalf("shutdown status = %d", stopped.StatusCode)
	}
	stopped.Body.Close()
	if code := awaitEntryExit(t, done); code != 0 {
		t.Fatalf("a requested shutdown exited with %d", code)
	}
	hostname, err := os.Hostname()
	if err != nil {
		t.Fatalf("os.Hostname: %v", err)
	}
	var ready map[string]any
	if err := json.Unmarshal([]byte(output.String()), &ready); err != nil {
		t.Fatalf("ready record = %q: %v", output.String(), err)
	}
	if ready["service"] != "Filo" || ready["device"] != hostname || ready["mode"] != "desktop-ipc" || ready["port"] != float64(port) {
		t.Fatalf("ready record = %q", output.String())
	}
	assertBuildIdentity(t, ready["build"], "gateway")
	assertBuildIdentity(t, info["build"], "gateway")
	if strings.Contains(output.String(), testToken) {
		t.Fatal("readiness disclosed the token")
	}
}

// desktopState reads the reported desktop state of one info record.
func desktopState(info map[string]any) string {
	desktop, _ := info["desktop"].(map[string]any)
	state, _ := desktop["state"].(string)
	return state
}

// desktopError reads the reported desktop error of one info record.
func desktopError(info map[string]any) string {
	desktop, _ := info["desktop"].(map[string]any)
	message, _ := desktop["error"].(string)
	return message
}
