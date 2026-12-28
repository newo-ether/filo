# Filo on Linux

Filo runs as two systemd **user** services. Use the same account and profile that run the coding clients. Setup supports x86-64 and ARM64. It refuses root, a missing user service manager and invalid home directories.

## Obtain a bundle

If your Agora Desktop build includes Filo, open **Settings → Remote**, select clients and install there. For a standalone installation, use the [one-command installer](#install-from-a-published-linux-release) or download [filo-linux.tar.gz](https://github.com/newo-ether/filo/releases/latest/download/filo-linux.tar.gz) for offline use. Keep all files from the same release together.

```sh
tar -xzf filo-linux.tar.gz
cd filo-linux
sha256sum -c checksums-linux.txt
sh ./install.sh --offline .
```

To build from source, install Git and the Go toolchain specified in [go.mod](https://github.com/newo-ether/filo/blob/main/go.mod), then run the following from a clean checkout. Use a new output directory for each build.

```sh
out="$(mktemp -d)/filo-linux"
sh scripts/build-linux.sh "$out"
sh "$out/install.sh" --offline "$out"
```

The bundle includes `filo-linux-amd64`, `filo-linux-arm64`, `checksums-linux.txt`, `install.sh`, the license and notices. Copy the whole directory to another Linux desktop to install it there. The destination needs a running systemd user session and standard shell utilities, including `sha256sum`.

### Install from a published Linux release

Use this command only for a [release](https://github.com/newo-ether/filo/releases) that lists the matching binary and `checksums-linux.txt`.

```sh
curl -fsSL https://raw.githubusercontent.com/newo-ether/filo/main/install.sh | sh
```

Setup downloads the matching binary and checksum file for one tag. The selector reads the controlling terminal, so the same interactive workflow works through a pipe. Use the arrow keys to move, **Space** to toggle, **A** to toggle all, **Enter** to confirm and **Esc** to cancel. Plain terminals also support a text selector.

## Pair and manage

Run the printed pairing command in a private terminal. The returned token grants remote access. Keep it out of logs, shell history and screenshots.

```sh
filo="${XDG_DATA_HOME:-$HOME/.local/share}/Filo/bin/filo"
"$filo" status
"$filo" pair
```

In Agora, add the computer under **Remote** with its reachable address, port and token. The default listener is `0.0.0.0:7435`. Setup leaves Linux firewall rules unchanged. Limit incoming connections to trusted peers.

Run commands from a **bundle directory** as the same account.

| Task | Command |
| --- | --- |
| Select clients, install or repair | `sh install.sh --offline .` |
| Upgrade with the saved clients | `sh install.sh upgrade --offline .` |
| Inspect detection and selected IDs | `sh install.sh list-clients --offline . --json` |
| Start, stop or restart | `sh install.sh restart --offline .` (replace `restart` as needed) |
| Remove integrations and retain pairing | `sh install.sh uninstall --offline . --keep-settings` |
| Remove integrations and pairing | `sh install.sh uninstall --offline .` |

For unattended setup, pass a comma-separated selection. This example listens only on loopback. A phone on another device needs a reachable interface. The installer accepts loopback, all IPv4 interfaces or an explicit tailnet IPv4 address.

```sh
sh install.sh --offline . --clients agora-desktop,opencode --bind 127.0.0.1 --port 7435
```

## Client behavior

Keep launching the native apps normally. Filo connects to the original owner. A selected source can be offline until a compatible session opens. A client that loads its plugin only at startup may need one normal relaunch after the first install. An already accepted turn remains with its native owner.

| Selection | What setup connects to |
| --- | --- |
| Agora Desktop | The app's private local bridge under the current account. |
| Codex Desktop | The packaged application's desktop entry and bundled runtime. A reversible per-user launcher sets `CODEX_CLI_PATH` for this app only. The package and system launcher are left intact. Use the app menu for the next launch. |
| Codex CLI | An existing shared daemon and a live terminal. A stored thread ID alone grants no access. |
| Claude Code and Claude Desktop | The Claude observer Mod under the selected profile. Selecting Desktop also installs the one-time permission hook. Desktop requires a configured **Code** session. For a managed gateway, launch the original app with the same XDG configuration directory as the Filo user service. See [Claude Desktop identity](claude-desktop-native-capabilities.md). |
| OpenCode CLI | The TUI plugin under `plugins/filo-terminal`. Only the currently open session is eligible. |
| OpenCode Desktop | The running desktop app and its native service. A standalone server is insufficient. |
| DeepSeek Harness | A managed plugin section in `cordis.patch.yml`. The app and web UI can share a session library. |
| Antigravity CLI and Desktop | Open a session in the original client. The app can use a configured [Enterprise Gateway](linux-remote-verification.md). In gateway mode the standalone CLI exposes a read-only transcript. |

Use the same `XDG_DATA_HOME`, `XDG_CONFIG_HOME`, `XDG_CACHE_HOME` and application profile overrides for setup, upgrades and the desktop launcher. Codex Desktop and Filo use `$XDG_CACHE_HOME/Filo` for live connection records, with `$HOME/.cache/Filo` as the default. Linux ignores imported Windows profile variables. If the desktop bundle is missing, the bridge leaves the standalone CLI alone. Both units and their private communication stay under this account. Their lifetime follows the user service manager.

## Verification

See [Linux Remote verification](linux-remote-verification.md) for per-client results, native login requirements and the difference between observation and control.

From a clean source checkout, use the output path produced by the build step.

```sh
go mod verify
go vet ./...
go test -count=1 -timeout=180s ./...
sh scripts/tests/linux-bootstrap.sh "$out"
```

The bootstrap tests cover local installation inputs, simulated release downloads, malformed redirects, checksum rejection and cleanup. Test actual services separately in a disposable account. Check fresh installation, repeated installation, upgrade, stop, restart, recovery after interruption and removal. Verify that the saved token and selected sources survive upgrade and that unrelated client configuration survives removal.

For a silent source, first inspect `systemctl --user status filo.service filo-worker.service` and the selected IDs. Check the original app's login and open a real conversation. Follow [the native session contract](session-providers.md) for per-client capabilities.
