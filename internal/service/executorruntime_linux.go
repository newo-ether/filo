package service

import "github.com/newo-ether/filo/internal/codexshim"

func resolveDesktopRuntime() (string, error) { return codexshim.DesktopExecutable() }
