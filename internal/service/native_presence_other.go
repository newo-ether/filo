//go:build !windows

package service

func holdsPresence(string, uint32) bool { return false }
