//go:build windows

package service

import (
	"fmt"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

func TestCLIAccessDeniedMatchesWin32Code(t *testing.T) {
	if !cliAccessDenied(windows.ERROR_ACCESS_DENIED) {
		t.Fatal("ERROR_ACCESS_DENIED was not recognised")
	}
	if !cliAccessDenied(fmt.Errorf("wrapped: %w", syscall.Errno(5))) {
		t.Fatal("a wrapped access denial was not recognised")
	}
	if cliAccessDenied(syscall.Errno(87)) {
		t.Fatal("ERROR_INVALID_PARAMETER must not count as alive")
	}
	if cliAccessDenied(nil) {
		t.Fatal("nil must not count as a denial")
	}
	// The POSIX constant differs from the Win32 code on Windows; the old
	// comparison silently never matched.
	if syscall.EACCES == windows.ERROR_ACCESS_DENIED {
		t.Fatal("expected the POSIX and Win32 constants to differ")
	}
}
