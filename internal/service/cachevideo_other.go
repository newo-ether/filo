//go:build !windows

package service

import "net/http"

func cachedVideoPath(string) bool                       { return false }
func serveCacheVideo(http.ResponseWriter, string) error { return unavailableImage() }
