//go:build !linux && !windows

package service

import "context"

func cliWriterOwners(context.Context) map[uint32]uint64 { return nil }
