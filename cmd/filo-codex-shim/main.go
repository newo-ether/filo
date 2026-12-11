// Command filo-codex-shim is the thin proxy Codex Desktop launches through
// CODEX_CLI_PATH. For Desktop it is an ordinary stdio app-server; underneath
// it runs the real native codex.exe on a loopback WebSocket endpoint and
// publishes that endpoint in one private runtime file that Filo discovers and
// joins as a second client. The contract and the full lifecycle live in
// internal/codexshim.
package main

import (
	"os"

	"github.com/newo-ether/filo/internal/codexshim"
)

func main() {
	os.Exit(codexshim.Run(codexshim.Options{
		Args:    os.Args[1:],
		Environ: os.Environ(),
	}))
}
