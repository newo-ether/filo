//go:build windows

package main

import (
	"debug/buildinfo"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/windows"
)

// The installer calls this only after encrypted readiness. Do not accept a
// caller-supplied path, follow redirects, or operate on extracted bundles.
func retireInstalledImages() int {
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return 1
	}
	bin := filepath.Join(root, "Filo", "bin")
	self, err := os.Executable()
	if err != nil || !strings.EqualFold(self, filepath.Join(bin, "FiloBackground.exe")) {
		return 1
	}
	resolved, err := filepath.EvalSymlinks(bin)
	if err != nil || !strings.EqualFold(resolved, bin) {
		return 1
	}
	if err := retireImages(bin); err != nil {
		return 1
	}
	return 0
}

// File.Replace used both shim names. Accept only the installer's GUID v4
// format, never arbitrary .old files or owner-created backup names.
var retiredName = regexp.MustCompile(`^(filo\.exe|filo-codex-shim(?:\.exe)?)\.[0-9a-f]{12}4[0-9a-f]{3}[89ab][0-9a-f]{15}\.old$`)

func retireImages(bin string) error {
	entries, err := os.ReadDir(bin)
	if err != nil {
		return err
	}
	for _, e := range entries {
		match := retiredName.FindStringSubmatch(e.Name())
		if match == nil || !e.Type().IsRegular() {
			continue
		}
		retireImage(filepath.Join(bin, e.Name()), strings.TrimSuffix(match[1], ".exe"))
	}
	return nil
}

func retireImage(path, command string) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	// Never unload an owner. Exclusive write access also rejects mapped images.
	// Use the same handle to verify the program and retire it, without executing
	// any candidate or reopening a potentially changed name.
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE,
		0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	var stat windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &stat) != nil || stat.NumberOfLinks != 1 ||
		stat.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_READONLY) != 0 ||
		stat.FileSizeHigh != 0 || stat.FileSizeLow > 128<<20 {
		return
	}
	var magic [2]byte
	if _, err := f.ReadAt(magic[:], 0); err != nil || string(magic[:]) != "MZ" {
		return
	}
	info, err := buildinfo.Read(f)
	const module = "github.com/newo-ether/filo"
	if err != nil || info.Main.Path != module || info.Path != module+"/cmd/"+command {
		return
	}
	disposition := [4]byte{1}
	// A scanner or a running process can keep an image pinned. Leave it to
	// the next successful install instead of interrupting the native window.
	_ = windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &disposition[0], uint32(len(disposition)))
}
