package linuxinstall

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/newo-ether/filo/internal/localuser"
	"golang.org/x/sys/unix"
)

const maxPayload = 128 << 20

type snapshot struct {
	data []byte
	mode os.FileMode
}

func digest(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

func encoded(v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return append(data, '\n')
}

func readFile(path string, limit int64) (snapshot, error) {
	f, err := localuser.OpenPrivate(path)
	if err != nil {
		if os.IsNotExist(err) {
			return snapshot{}, nil
		}
		return snapshot{}, fmt.Errorf("protected file unavailable (%s)", filepath.Base(path))
	}
	defer f.Close()
	return readOpened(f, limit)
}
func readOpened(f *os.File, limit int64) (snapshot, error) {
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > limit {
		return snapshot{}, errors.New("unexpected component size or type")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != st.Size() {
		return snapshot{}, errors.New("component changed while reading")
	}
	return snapshot{data, st.Mode().Perm()}, nil
}

// Shared settings such as cordis.patch.yml and desktop entries need not
// be 0600. Plugin installation preserves their existing mode.
func readPatch(path string) (snapshot, error) {
	fd, err := unix.Open(path, unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		if os.IsNotExist(err) {
			return snapshot{}, nil
		}
		return snapshot{}, errors.New("unreadable client configuration")
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&0022 != 0 || st.Nlink != 1 {
		return snapshot{}, errors.New("unsafe client configuration permissions")
	}
	return readOpened(f, 1<<20)
}

// Reject unsafe parents instead of resolving a managed destination through
// a link. Walk from the profile root so mounted home directories still work.
func checkParents(base, dir string, create bool) error {
	rel, err := filepath.Rel(base, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return errors.New("destination outside selected profile")
	}
	path := base
	sealed := false
	for _, part := range append([]string{"."}, strings.Split(rel, string(filepath.Separator))...) {
		path = filepath.Join(path, part)
		var st unix.Stat_t
		err = unix.Lstat(path, &st)
		if errors.Is(err, unix.ENOENT) {
			if !create {
				return nil
			}
			if e := os.Mkdir(path, 0700); e != nil && !os.IsExist(e) {
				return e
			}
			err = unix.Lstat(path, &st)
		}
		if err != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != uint32(os.Geteuid()) || (!sealed && st.Mode&0022 != 0) {
			return fmt.Errorf("unsafe profile directory (%s)", filepath.Base(path))
		}
		// On user-private home directories Debian commonly creates 0775
		// subdirectories. The unsearchable ancestor still excludes other users.
		sealed = sealed || st.Mode&0011 == 0
	}
	return nil
}

func (p layout) check(path string, create bool) error {
	for _, base := range []string{p.home, p.config, p.data} {
		rel, err := filepath.Rel(base, path)
		if err == nil && filepath.IsLocal(rel) && rel != "." {
			return checkParents(base, filepath.Dir(path), create)
		}
	}
	return errors.New("component destination escaped profile")
}

func writeAtomic(path string, v snapshot) error {
	parent := filepath.Dir(path)
	if v.data == nil {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	} else {
		f, err := os.CreateTemp(parent, ".filo-")
		if err != nil {
			return err
		}
		temp := f.Name()
		defer os.Remove(temp)
		if _, err = f.Write(v.data); err == nil {
			err = f.Chmod(v.mode)
		}
		if err == nil {
			err = f.Sync()
		}
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			return err
		}
		if err = os.Rename(temp, path); err != nil {
			return err
		}
	}
	d, err := os.Open(parent)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

type change struct {
	path          string
	before, after snapshot
	patch         bool
}

func (c change) current() (snapshot, error) {
	if c.patch {
		return readPatch(c.path)
	}
	return readFile(c.path, maxPayload)
}
func equal(a, b snapshot) bool {
	return (a.data == nil) == (b.data == nil) && bytes.Equal(a.data, b.data) && a.mode == b.mode
}

type changes struct {
	paths   layout
	files   []change
	owned   map[string]string
	managed map[string]string
}

func (c *changes) append(ch change) error {
	if equal(ch.before, ch.after) {
		return nil
	}
	if slices.ContainsFunc(c.files, func(other change) bool { return ch.path == other.path }) {
		return errors.New("overlapping managed paths")
	}
	c.files = append(c.files, ch)
	return nil
}

func (c *changes) manage(slot, path string, data []byte, mode os.FileMode) error {
	known, had := c.owned[slot]
	if !had && data == nil {
		return nil
	}
	if err := c.paths.check(path, false); err != nil {
		return err
	}
	before, err := readFile(path, maxPayload)
	if err != nil {
		return err
	}
	if before.data != nil && (!had || digest(before.data) != known) {
		return fmt.Errorf("preserved externally changed file (%s)", slot)
	}
	delete(c.owned, slot)
	var after snapshot
	if data != nil {
		c.managed[slot] = digest(data)
		after = snapshot{data, mode}
	}
	return c.append(change{path, before, after, false})
}

func (c *changes) apply(ch change) error {
	if err := c.paths.check(ch.path, true); err != nil {
		return err
	}
	now, err := ch.current()
	if err != nil || !equal(ch.before, now) {
		return errors.New("a setup target changed during installation")
	}
	return writeAtomic(ch.path, ch.after)
}
