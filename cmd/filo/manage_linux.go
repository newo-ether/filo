package main

import (
	"os"
	"path/filepath"

	"github.com/newo-ether/filo/internal/codexshim"
	"github.com/newo-ether/filo/internal/linuxinstall"
)

// The installer deploys the verified image under both names. Do not use
// argv[0]: only the dedicated Desktop copy may proxy a native invocation.
func manage(args []string) (int, bool) {
	exe, err := os.Executable()
	if err == nil && filepath.Base(exe) == linuxinstall.DesktopBridge {
		return codexshim.Run(codexshim.Options{Args: args, Environ: os.Environ()}), true
	}
	return linuxinstall.Handle(args)
}
