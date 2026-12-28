//go:build !windows

package service

import (
	"context"
	"net/http"
)

func cliRecordedStart(_ int, fallback string) string                                { return fallback }
func verifiedTUIRecords(_ context.Context, records []cliTUIProcess) []cliTUIProcess { return records }

func terminalProofs(context.Context, string) map[uint32]uint64 { return nil }
func verifiedGravityClient(uint32, uint64) *http.Client        { return nil }

func startTerminalProofs([]string, string) (func(), error) { return func() {}, nil }
