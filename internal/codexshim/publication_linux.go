package codexshim

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/newo-ether/filo/internal/localuser"
	"golang.org/x/sys/unix"
)

// A second Desktop process must not replace the first process's capability
// file. Keep the inode: unlinking a flock'd file creates a second lock domain.
func claimPublication(path string) (func(), error) {
	if !localuser.PrivateDir(filepath.Dir(path)) {
		return nil, localuser.ErrPrivate
	}
	fd, err := unix.Open(path+".publisher", unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_CREAT|unix.O_RDWR|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	release := func() { _ = unix.Close(fd) }
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		release()
		return nil, errors.New("Invalid Codex rendezvous lock")
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		release()
		return nil, err
	}
	return release, nil
}
