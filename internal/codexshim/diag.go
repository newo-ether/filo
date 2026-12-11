package codexshim

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// DiagnosticFileName holds the shim's append-only diagnostic log. It mirrors
// every shim event into one file beside the runtime record so a run inside
// the Desktop sandbox stays observable from outside the package.
const DiagnosticFileName = "codex-desktop-shim-diagnostic.log"

// diagnosticSizeCap truncates the log past this size so a long-lived machine
// never accumulates unbounded history.
const diagnosticSizeCap = 512 * 1024

var (
	diagOnce sync.Once
	diagPath string
)

func diagnosticPath() string {
	diagOnce.Do(func() {
		if dir, err := DefaultDir(); err == nil {
			diagPath = filepath.Join(dir, DiagnosticFileName)
			return
		}
		if temp := os.Getenv("TEMP"); temp != "" {
			diagPath = filepath.Join(temp, "filo-codex-shim-diagnostic.log")
		}
	})
	return diagPath
}

// logDiagnostic appends one UTC-stamped line to the diagnostic file and is a
// no-op when no writable location can be resolved. Every line is redacted
// before it reaches the file, so a mirrored credential never persists.
func logDiagnostic(format string, args ...any) {
	path := diagnosticPath()
	if path == "" {
		return
	}
	if info, err := os.Stat(path); err == nil && info.Size() > diagnosticSizeCap {
		_ = os.Truncate(path, 0)
	}
	if dir := filepath.Dir(path); dir != "" {
		_ = os.MkdirAll(dir, 0o700)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	stamp := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	_, _ = fmt.Fprintf(file, "%s %s\n", stamp, redactDiagnostic(fmt.Sprintf(format, args...)))
}

// reportDiag writes one operator-facing diagnostic to stderr and mirrors it
// into the diagnostic file. Both copies carry the redacted line only.
func reportDiag(stderr io.Writer, format string, args ...any) {
	line := shimDiagnosticPrefix + redactDiagnostic(fmt.Sprintf(format, args...))
	_, _ = fmt.Fprint(stderr, line+"\n")
	logDiagnostic("%s", line)
}

// The redaction patterns remove every credential shape the bridge can observe:
// secret JSON fields, bearer header values and JWTs, including a JWT the
// preview truncated mid-token. They are deliberately broad; a diagnostic log
// never needs a secret to stay useful.
var (
	redactedSecretField = regexp.MustCompile(`(?i)"(authtoken|accesstoken|refreshtoken|idtoken|token|apikey|api_key|authorization)"(\s*:\s*)"[^"]*"`)
	redactedBearer      = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{8,}`)
	redactedJWT         = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{4,}(?:\.[A-Za-z0-9_-]*){0,2}`)
)

// redactDiagnostic replaces every secret-shaped substring of one diagnostic
// line with a placeholder. The result is idempotent: placeholders never match
// the patterns again.
func redactDiagnostic(line string) string {
	line = redactedSecretField.ReplaceAllString(line, `"$1"$2"[redacted]"`)
	line = redactedBearer.ReplaceAllString(line, "Bearer [redacted]")
	line = redactedJWT.ReplaceAllString(line, "[redacted-jwt]")
	return line
}

// The tap mirrors a bounded amount of bridged traffic into the diagnostic log
// so one Desktop launch reveals exactly which request failed.
const (
	tapBudget       = 24
	tapPreviewLimit = 500
)

var tapCount int64

type tapReader struct{ inner io.Reader }

func (r *tapReader) Read(p []byte) (int, error) {
	n, err := r.inner.Read(p)
	if n > 0 && atomic.AddInt64(&tapCount, 1) <= tapBudget {
		logDiagnostic("tap stdin +%d: %s", n, tapPreview(p[:n]))
	}
	return n, err
}

type tapWriter struct{ inner io.Writer }

func (w *tapWriter) Write(p []byte) (int, error) {
	if atomic.AddInt64(&tapCount, 1) <= tapBudget {
		logDiagnostic("tap stdout +%d: %s", len(p), tapPreview(p))
	}
	return w.inner.Write(p)
}

func tapPreview(b []byte) string {
	s := strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\t':
			return ' '
		}
		return r
	}, string(b))
	if len(s) > tapPreviewLimit {
		s = s[:tapPreviewLimit] + "..."
	}
	return s
}
