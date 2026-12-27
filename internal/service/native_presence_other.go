//go:build !windows && !linux

package service

func holdsPresence(string, uint32) bool { return false }
