package service

import (
	"context"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// requestTiming collects the per-segment durations of one request into the
// Server-Timing response header. The cost is a handful of mutex-guarded appends
// per request, so the instrumentation stays permanently enabled as a low-cost
// diagnostic surface. A nil receiver keeps every method inert, and request
// paths that never create a timing never pay for one.
type requestTiming struct {
	start    time.Time
	layer    string
	mu       sync.Mutex
	segments []string
}

// add appends one Server-Timing segment. The detail must not carry quotes or
// newlines; add sanitizes them defensively.
func (timing *requestTiming) add(name, detail string, elapsed time.Duration) {
	if timing == nil {
		return
	}
	detail = strings.Map(func(r rune) rune {
		if r == '"' || r == '\n' || r == '\r' {
			return ' '
		}
		return r
	}, detail)
	milliseconds := strconv.FormatFloat(float64(elapsed.Microseconds())/1000, 'f', 1, 64)
	timing.mu.Lock()
	timing.segments = append(timing.segments, name+";desc=\""+detail+"\";dur="+milliseconds)
	timing.mu.Unlock()
}

// header renders every collected segment, or an empty string when none was.
func (timing *requestTiming) header() string {
	if timing == nil {
		return ""
	}
	timing.mu.Lock()
	defer timing.mu.Unlock()
	if len(timing.segments) == 0 {
		return ""
	}
	return strings.Join(timing.segments, ", ")
}

// requestTimingEnabled gates the per-request stderr line. The encrypted
// Conch channel never forwards response headers, so a Server-Timing header
// cannot reach an encrypted client; the log line is the only way to read the
// breakdown of a gateway request. Default off keeps production silent.
var requestTimingEnabled = sync.OnceValue(func() bool {
	value := os.Getenv("FILO_REQUEST_TIMING")
	return value == "1" || value == "true"
})

// log renders one diagnostic line of the collected segments. It never writes
// unless the gate is on and the collector exists.
func (timing *requestTiming) log(layer, method, path string, status int) {
	if timing == nil || !requestTimingEnabled() {
		return
	}
	timing.mu.Lock()
	segments := append([]string(nil), timing.segments...)
	timing.mu.Unlock()
	line := "timing: layer=" + layer + " method=" + method + " path=" + path +
		" status=" + strconv.Itoa(status) +
		" total=" + strconv.FormatFloat(float64(time.Since(timing.start).Microseconds())/1000, 'f', 1, 64) + "ms"
	if len(segments) > 0 {
		line += " segments=[" + strings.Join(segments, " | ") + "]"
	}
	_, _ = os.Stderr.WriteString(line + "\n")
}

type timingKey struct{}

// withRequestTiming installs one collector on the request context. The layer
// names the total segment so a gateway and a helper response stay distinct.
func withRequestTiming(ctx context.Context, layer string) (context.Context, *requestTiming) {
	timing := &requestTiming{start: time.Now(), layer: layer}
	return context.WithValue(ctx, timingKey{}, timing), timing
}

// requestTimingFrom resolves the collector of one request, or nil when the
// request never created one.
func requestTimingFrom(ctx context.Context) *requestTiming {
	if ctx == nil {
		return nil
	}
	timing, _ := ctx.Value(timingKey{}).(*requestTiming)
	return timing
}
