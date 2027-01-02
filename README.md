# Filo

Install Filo on your computer to follow coding sessions, send messages and answer approval requests from [Agora](https://github.com/newo-ether/Agora) on your phone.

## Install on Windows

Open **PowerShell as administrator** and run the command below.

```powershell
Set-ExecutionPolicy Bypass -Scope Process -Force; irm https://raw.githubusercontent.com/newo-ether/filo/main/install.ps1 | iex
```

Choose the clients you use under one Windows account and confirm. Desktop clients don't need a separate CLI.

## Install on Linux

Run as your **regular user** in a systemd session on x86-64 or ARM64. Do not use `sudo`.

```sh
curl -fsSL https://raw.githubusercontent.com/newo-ether/filo/main/install.sh | sh
```

Select clients with **Space** and confirm with **Enter**.

Both commands install or upgrade to the [latest published release](https://github.com/newo-ether/filo/releases/latest). You can also install Filo from **Settings → Remote** in Agora Desktop or [install offline](#install-offline).

## Connect your phone

1. Open **Remote** in Agora, add a device and give it a name.
2. Enter the computer's reachable address, for example `http://100.64.0.12:7435`. Replace the example IP with your own. Use the port shown by setup.
3. Paste the private access token. Windows prints it after setup. On Linux, run the `pair` command shown by the installer. If you use Agora Desktop, you can instead scan its pairing code in **Settings → Remote** and review the address before saving. Keep the code private.
4. Start your coding client as usual. Select the device and client in Agora, then open a session.

Keep the token and installer output private. New installations listen on all IPv4 interfaces by default. Restrict access to trusted peers. The Windows installer manages a tailnet-only firewall rule. Linux keeps your existing firewall rules.

[Supported clients](#supported-clients) · [Troubleshooting](#troubleshooting) · [Windows setup](docs/windows-installer.md) · [Linux setup](docs/linux-installer.md) · [Development](#development)

## Install offline

**Windows** · Extract the entire ZIP. Open PowerShell as administrator in the extracted Filo directory and run `.\Install-Filo.ps1`. Setup verifies the bundle and installs that exact build. See [Windows setup](docs/windows-installer.md).

**Linux** · Extract [filo-linux.tar.gz](https://github.com/newo-ether/filo/releases/latest/download/filo-linux.tar.gz). Open the extracted directory and run `sh ./install.sh --offline .` as your regular user. See [Linux setup](docs/linux-installer.md) for prerequisites and service controls.

## Supported clients

**CLI sessions must be open.** A live terminal can show an empty prompt or a conversation just selected with `/resume`. Exiting the CLI removes the session from Remote. Desktop clients can also expose saved conversations when their native interfaces allow it. The table describes the integrations on `main`.

| Client | What you can do in Agora |
| --- | --- |
| **Agora Desktop** | Chat, manage the queue, answer prompts, attach files, check draft context, select system prompts and models, compact context, regenerate replies, switch branches and fork. |
| **Codex Desktop** | Search history, open or create tasks, steer or stop a turn, change model settings, rename or archive tasks and exchange files. |
| **Codex CLI** | Follow a live terminal, send, steer, stop the current turn and adjust model or effort. |
| **Claude Desktop** | Follow **Code** sessions, send, insert, stop, adjust effort, rename and answer supported one-time permissions. Chat and Cowork are outside this integration. |
| **Claude Code** | Read live messages and tools, send, insert, stop and answer supported permission requests. |
| **OpenCode Desktop** | Use the OpenCode controls below, plus browse history, create, archive and restore conversations. |
| **OpenCode CLI** | Follow the active TUI, send, steer, stop, switch models or variants, answer prompts, rename, compact and exchange files. |
| **DeepSeek Harness** | Open or create app and web conversations, send, steer, stop, change model, effort or permissions, compact, rename, answer prompts and exchange files. |
| **Antigravity Desktop** | Browse the app's conversations. Creating a chat needs a usable native model catalog. Sign in or use an [Enterprise Gateway](docs/linux-remote-verification.md). |
| **Antigravity CLI** | Follow open `agy` sessions. Its native hub adds idle input, stop, model and effort, approvals and files. Standalone Linux sessions are read-only. |

Select each CLI once. Filo includes that account's open console, SSH and [administrator terminals](docs/windows-installer.md#administrator-terminals) in the same list. Remote actions run with the terminal's privileges and follow its native approval rules. Closing the CLI removes the session from Remote.

A Windows [DeepSeek Harness service](docs/windows-installer.md#deepseek-harness-service) runs under a separate account. Select it explicitly if needed. Bulk selection excludes this service.

For version requirements and native limitations, see [client details](docs/client-notes.md) and the [session provider guide](docs/session-providers.md).

## Troubleshooting

| Symptom | First check |
| --- | --- |
| The phone cannot connect | Check the computer address, port, firewall and pairing token. `0.0.0.0` is a listen address. Use a reachable device IP in Agora. |
| The computer is online but a client is offline | Open the selected client under the account you chose at setup. A client that loads plugins at launch may need to be reopened once. |
| A conversation is missing | For a CLI, select the session in a live terminal of the configured account. No new message is required. Desktop libraries hide empty drafts. |
| A control is missing | Check [native capabilities](docs/session-providers.md). Model menus, approvals, context usage and creation depend on the connected client. |
| A send was interrupted | Check the original session before retrying. Filo avoids replaying a request when its outcome is unknown. |

## How it works

Agora connects to a Filo gateway over an [authenticated, encrypted channel](docs/encrypted-public-api.md). A private adapter connects to the selected session through the client's native API, plugin or local bridge. The original client owns its history, sign-in and active work. Stopping Filo leaves accepted native turns running.

On Windows the gateway runs as a service and connects to an account-specific adapter. On Linux both processes run as systemd user services. The transport is shared with [Conch](https://github.com/newo-ether/conch).

## Development

Start with the [architecture](docs/agent-connection-architecture.md), [Codex connection contract](docs/codex-connection-contract.md) and [error handling](docs/errors.md). The [CI workflow](https://github.com/newo-ether/filo/blob/main/.github/workflows/ci.yml) checks pushes to `main`, pull requests into `main` and version tags on Windows and Linux.

- Use the Go version in [go.mod](https://github.com/newo-ether/filo/blob/main/go.mod). Run `go mod verify`, `go vet ./...` and `go test -count=1 -timeout=180s ./...`. Each maintained source file must stay below the 800-line gate.
- On Windows run `.\scripts\run-windows-tests.ps1`. On Linux run [the bootstrap checks](docs/linux-installer.md#verification).
- Check real installation, rollback, native session survival and mobile behavior separately. Keep credentials, raw transcripts, logs and machine-specific data out of commits.

### Installer languages

Installer prompts and progress use the Windows UI culture or the Linux message locale (`LC_ALL`, `LC_MESSAGES`, `LANG`). Unsupported languages fall back to English. The embedded catalogs need no runtime download. For translation changes, edit `scripts/installer-locales.tsv`, run `python scripts/installer-locales.py` and verify using `--check`. Stable IDs, CLI options and machine-readable output do not depend on the locale.

## Build an offline Windows bundle

Use a clean checkout, Windows PowerShell, Git, Go and a verified local [NSSM](https://nssm.cc/) executable. Replace the example NSSM path with your own.

```powershell
git clone https://github.com/newo-ether/filo.git
cd filo
go vet ./...
go test ./...
.\scripts\run-windows-tests.ps1
.\scripts\build-windows.ps1 -WrapperPath 'C:\Tools\nssm.exe' -OutputDirectory '.\dist'
```

Extract the complete ZIP and run `Install-Filo.ps1` as administrator. The bundle includes the binaries, setup scripts, notices and per-file SHA-256 manifest. See [Windows setup](docs/windows-installer.md) for discovery, unattended installation and removal.

## License

Copyright (c) 2026 Newo Ether.

The current Filo source is licensed under the **GNU General Public License,
version 3 only (SPDX: GPL-3.0-only)**. See [LICENSE](LICENSE) for the full terms.
This declaration applies to project-owned source, scripts and documentation unless
a file explicitly states another license. Third-party components retain their own
copyright and license terms; see [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt).

Forks and commercial use are welcome. When distributing covered modified versions,
preserve copyright and license notices, identify modifications, and provide the
complete corresponding source under GPLv3. The project license does not imply
upstream endorsement of a modified distribution.

The Conch dependency is licensed separately under GPLv3 by the same author.
Earlier Filo snapshots did not contain a project-wide license; this declaration
licenses the current source and does not describe those snapshots as MIT-licensed.

Release ZIPs contain this license and third-party notices. Obtain corresponding
source from the source archive of the same release tag, or check out the exact
revision recorded in the ZIP's `manifest.json`. Build instructions and scripts are
included in that source; Go modules, including Conch, are fetched at the versions
pinned in `go.mod`. Independently installed Codex Desktop remains a separate
product and is not relicensed by Filo.

## Optional Tailcat gateway

For a build with this feature, choose IP (default), Tailcat or both.
The Windows installer accepts `-Transport ip|tailcat|both`. The Linux
install command accepts `--transport ip|tailcat|both`. Omit it on upgrade
to preserve the choice. When switching from loopback to LAN, explicitly
set the desired bind address. The private user worker stays local.
Only the authenticated public gateway is exported on virtual TCP 7435.
Tailcat-only mode retains the loopback endpoint for local service checks.
A manually configured standalone entry can opt in with the same
`transport` property and its required loopback bind.

Keep the service-owned `tailcat.json` private alongside the gateway token.
The desktop pairing UI reads only the route over the protected management
channel. Select Tailcat and scan or enter the masked address and token.
Treat both QR codes and manual values as credentials. Hiding a QR code
does not revoke a saved token. Preserve the identity on updates. On
compromise retire both credentials with the service stopped and re-pair.
The tunnel may relay over public DERP and upgrade to direct. Failures do
not change the route selected by the client.
