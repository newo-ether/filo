//go:build !linux

package service

import (
	"context"
	"github.com/newo-ether/filo/internal/windowsapp"
	"os"
)

func validSourceAccount(id string) bool { return systemServiceSIDPattern.MatchString(id) }
func sourceHome(ctx context.Context, id string) (string, error) {
	return windowsapp.NativeHome(ctx, id)
}
func localDataDir() string                          { return os.Getenv("LOCALAPPDATA") }
func openProfileFile(path string) (*os.File, error) { return os.Open(path) }
