//go:build windows

package service

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/windows"
)

var receivedVideo = regexp.MustCompile(`^received-([0-9a-f]{64})\.mp4$`)

func videoCachePath(name string) string {
	root, err := os.UserCacheDir()
	if err != nil || !absoluteLocal(root) || !receivedVideo.MatchString(name) {
		return ""
	}
	return filepath.Join(root, "AgoraDesktop", "markdown-media", name)
}

func cachedVideoPath(path string) bool {
	expected := videoCachePath(filepath.Base(path))
	return expected != "" && strings.EqualFold(filepath.FromSlash(path), expected)
}

func serveCacheVideo(w http.ResponseWriter, name string) error {
	path := videoCachePath(name)
	if path == "" {
		return unavailableImage()
	}
	// Deny writes and replacement from verification through the last response byte.
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return unavailableImage()
	}
	h, err := windows.CreateFile(ptr, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return unavailableImage()
	}
	file := os.NewFile(uintptr(h), path)
	defer file.Close()
	var details windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &details) != nil || details.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || details.NumberOfLinks != 1 {
		return unavailableImage()
	}
	// A directory junction must not redirect this exception to another tree.
	buf := make([]uint16, len(path)+8)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	if err != nil || int(n) >= len(buf) || !strings.EqualFold(workspaceRoot(windows.UTF16ToString(buf[:n])), path) {
		return unavailableImage()
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > artifactMax {
		return unavailableImage()
	}
	hash := sha256.New()
	if _, err := io.CopyN(hash, file, info.Size()); err != nil || hex.EncodeToString(hash.Sum(nil)) != receivedVideo.FindStringSubmatch(name)[1] {
		return unavailableImage()
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return unavailableImage()
	}
	return writeArtifact(w, file, info.Size(), "video/mp4")
}
