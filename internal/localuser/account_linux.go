// Package localuser contains Linux per-user paths and owner checks used by
// the Filo gateway, its adapters, and the local installer.
package localuser

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"golang.org/x/sys/unix"
	"net"
	"os"
	"path/filepath"
	"strconv"
)

var ErrPrivate = errors.New("Filo requires a private local endpoint owned by the current user")

func UID() string { return strconv.Itoa(os.Geteuid()) }

func Data() string {
	if data := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(data) {
		return filepath.Clean(data)
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return ""
	}
	return filepath.Join(home, ".local", "share")
}

func PrivateDir(path string) bool {
	var stat unix.Stat_t
	return filepath.IsAbs(path) && unix.Lstat(filepath.Clean(path), &stat) == nil && stat.Mode&unix.S_IFMT == unix.S_IFDIR &&
		stat.Uid == uint32(os.Geteuid()) && stat.Mode&0077 == 0
}

func EnsurePrivate(path string) error {
	if !filepath.IsAbs(path) {
		return ErrPrivate
	}
	if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if !PrivateDir(path) {
		return ErrPrivate
	}
	return nil
}

// Keep this selection and the digest length in sync with the JS plugin
// and Agora Desktop's LinuxFilo. AF_UNIX allows 107 non-NUL path bytes.
func Runtime() (string, error) {
	base := os.Getenv("XDG_RUNTIME_DIR")
	if len(base) > 54 || !PrivateDir(base) {
		base = filepath.Join("/run/user", UID())
	}
	path := filepath.Join(base, "filo")
	if _, err := os.Lstat(base); os.IsNotExist(err) {
		path = "/tmp/filo-" + UID()
	} else if !PrivateDir(base) {
		return "", ErrPrivate
	}
	return path, EnsurePrivate(path)
}

func Endpoint(name string) (string, error) {
	dir, err := Runtime()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(name))
	return filepath.Join(dir, hex.EncodeToString(sum[:20])+".sock"), nil
}

// Check the actual descriptor before reading. O_NONBLOCK prevents a stale
// FIFO from blocking service startup or revocation.
func OpenPrivate(path string) (*os.File, error) {
	if !filepath.IsAbs(path) {
		return nil, ErrPrivate
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	return privateFile(fd, path)
}

// OpenPrivateIn rejects symlinks, absolute paths and traversal anywhere below
// the native profile. A caller must not retry an unsupported open as a plain open.
func OpenPrivateIn(root, relative string) (*os.File, error) {
	if !filepath.IsAbs(root) || !filepath.IsLocal(relative) {
		return nil, ErrPrivate
	}
	dir, err := unix.Open(root, unix.O_DIRECTORY|unix.O_PATH|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	var st unix.Stat_t
	if unix.Fstat(dir, &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&0022 != 0 {
		return nil, ErrPrivate
	}
	fd, err := unix.Openat2(dir, relative, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV,
	})
	if err != nil {
		return nil, err
	}
	return privateFile(fd, filepath.Join(root, relative))
}

func privateFile(fd int, path string) (*os.File, error) {
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0 {
		unix.Close(fd)
		return nil, ErrPrivate
	}
	return os.NewFile(uintptr(fd), path), nil
}

// Peer authenticates the connected process, even across a socket replacement.
func Peer(conn net.Conn) (uint32, error) {
	c, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, ErrPrivate
	}
	fd, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var peer *unix.Ucred
	err = fd.Control(func(s uintptr) { peer, _ = unix.GetsockoptUcred(int(s), unix.SOL_SOCKET, unix.SO_PEERCRED) })
	if err != nil || peer == nil || peer.Pid <= 0 || peer.Uid != uint32(os.Geteuid()) {
		return 0, ErrPrivate
	}
	return uint32(peer.Pid), nil
}
