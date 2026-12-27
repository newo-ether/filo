package localuser

import (
	"bytes"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func Proc(pid uint32) string { return filepath.Join("/proc", strconv.FormatUint(uint64(pid), 10)) }

func Running(pid uint32) bool {
	var s unix.Stat_t
	root := Proc(pid)
	if pid == 0 || unix.Stat(root, &s) != nil || s.Uid != uint32(os.Geteuid()) {
		return false
	}
	data, err := os.ReadFile(filepath.Join(root, "stat"))
	i := bytes.LastIndex(data, []byte(") "))
	return err == nil && i > 0 && i+2 < len(data) && data[i+2] != 'Z' && data[i+2] != 'X'
}

func Image(pid uint32) string {
	if !Running(pid) {
		return ""
	}
	path, err := os.Readlink(filepath.Join(Proc(pid), "exe"))
	if err != nil || !filepath.IsAbs(path) {
		return ""
	}
	return strings.TrimSuffix(path, " (deleted)")
}

func Args(pid uint32) []string {
	handle, err := os.Open(filepath.Join(Proc(pid), "cmdline"))
	if err != nil {
		return nil
	}
	defer handle.Close()
	b, err := io.ReadAll(io.LimitReader(handle, 128<<10))
	if err != nil || len(b) == 0 || len(b) == 128<<10 || b[len(b)-1] != 0 {
		return nil
	}
	return strings.Split(string(b[:len(b)-1]), "\x00")
}

// Visit images of this account only. A returning true stops the scan.
func Visit(name string, visit func(pid uint32, path string) bool) bool {
	root, err := os.Open("/proc")
	if err != nil {
		return false
	}
	defer root.Close()
	for {
		batch, err := root.Readdirnames(256)
		for _, entry := range batch {
			id, err := strconv.ParseUint(entry, 10, 32)
			if err != nil || id == 0 {
				continue
			}
			// Filter by the kernel's short task name before reading anything else.
			if len(name) < 16 {
				raw, e := os.ReadFile(filepath.Join("/proc", entry, "comm"))
				if e != nil || string(raw) != name+"\n" {
					continue
				}
			}
			pid := uint32(id)
			if image := Image(pid); image != "" && filepath.Base(image) == name && visit(pid, image) {
				return true
			}
		}
		if err != nil {
			return false
		}
	}
}

// OwnsFD matches the kernel object in the process descriptor table. No
// application file descriptor is duplicated or modified.
func OwnsFD(pid uint32, match func(string) bool) bool {
	dir := filepath.Join(Proc(pid), "fd")
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	for {
		names, e := f.Readdirnames(128)
		for _, name := range names {
			if match(filepath.Join(dir, name)) {
				return true
			}
		}
		if e != nil {
			return false
		}
	}
}
