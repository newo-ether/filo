//go:build !linux

package main

func manage([]string) (int, bool) { return 0, false }
