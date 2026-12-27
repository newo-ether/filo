package service

import (
	"context"
	"errors"
	"github.com/newo-ether/filo/internal/localuser"
	"os"
	"strconv"
)

func validSourceAccount(id string) bool {
	uid, err := strconv.ParseUint(id, 10, 32)
	return err == nil && uid > 0 && uid < 4294967295 && strconv.FormatUint(uid, 10) == id
}

func verifySourceUser(uid string) error {
	if !validSourceAccount(uid) || uid != localuser.UID() || os.Getuid() != os.Geteuid() {
		return errors.New("Filo requires the selected ordinary Linux user")
	}
	return nil
}
func sourceHome(ctx context.Context, uid string) (string, error) {
	if err := verifySourceUser(uid); err != nil {
		return "", err
	}
	return codexHome(ctx)
}
func localDataDir() string                          { return localuser.Data() }
func openProfileFile(path string) (*os.File, error) { return localuser.OpenPrivate(path) }
