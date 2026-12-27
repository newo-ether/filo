// Command filo runs the Desktop IPC gateway, standalone gateway and private
// task executor from one executable.
package main

import (
	"os"

	"github.com/newo-ether/filo/internal/claude"
	"github.com/newo-ether/filo/internal/service"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "claude-permission" {
		claude.RunDesktopPermission(os.Stdin, os.Stdout)
		return
	}
	if code, handled := manage(os.Args[1:]); handled {
		os.Exit(code)
	}
	os.Exit(service.Main(os.Args[1:], os.Stderr))
}
