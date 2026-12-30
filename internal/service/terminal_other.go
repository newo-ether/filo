//go:build !windows

package service

import (
	"context"
	"net/http"
)

func cliPumpPeer(*http.Request) int { return 0 }

func cliRecordedStart(_ int, fallback string) string { return fallback }

// Only Windows has an authenticated wrapper proof. Linux terminals must
// pass native same-user, image, controlling TTY and kernel birth checks.
func verifiedTUIRecords(context.Context, []cliTUIProcess) []cliTUIProcess { return nil }

func terminalProofs(context.Context, string) map[uint32]uint64 { return nil }
func verifiedGravityClient(uint32, uint64) *http.Client        { return nil }

func startTerminalProofs([]string, string) (func(), error) { return func() {}, nil }
