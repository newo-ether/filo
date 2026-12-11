package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestServerResponsesCarryServerTiming pins the permanent diagnostic surface:
// every served response carries a Server-Timing header with the layer total,
// so a per-request breakdown is readable from the wire without debug logs.
func TestServerResponsesCarryServerTiming(t *testing.T) {
	token := strings.Repeat("c", 64)
	server, err := NewServer(ServerOptions{Token: token, Sessions: newFakeSessions(0)})
	if err != nil {
		t.Fatalf("build the server: %v", err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/v1/info", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	server.ServeHTTP(recorder, request)
	if status := recorder.Result().StatusCode; status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	value := recorder.Result().Header.Get("Server-Timing")
	if !strings.Contains(value, "desktop-total;") {
		t.Fatalf("Server-Timing = %q, want the desktop total segment", value)
	}
}

// TestRequestTimingNilSafe keeps the collector optional: paths without a
// collector never pay for the instrumentation.
func TestRequestTimingNilSafe(t *testing.T) {
	var timing *requestTiming
	timing.add("x", "y", time.Second)
	if value := timing.header(); value != "" {
		t.Fatalf("nil collector rendered %q", value)
	}
	if requestTimingFrom(nil) != nil {
		t.Fatal("a nil context resolved a collector")
	}
}
