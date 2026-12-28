# Client notes

See [installation](../README.md), the [client overview](../README.md#supported-clients) and [native requirements](session-providers.md) for the full client list.

## Codex Desktop

| Capability | Behavior |
| --- | --- |
| Tasks and history | Search the native catalog; read the latest bounded page, then load older messages on demand. |
| Live tasks | Follow the original owner through verified Desktop IPC; send, steer and stop using native turn identity. |
| New tasks | Create on the first explicit Send, using the unmodified runtime supplied by Desktop when IPC cannot provide creation. Immediate Desktop sidebar visibility is not guaranteed. |
| Task management | Rename and archive through native APIs. Archive preserves the original records. |
| Model settings | Read supported models, thinking levels and service tiers; apply them to subsequent turns. |
| Progress and questions | Follow a thread goal and the current turn's plan independently. Answer pending questions while the original owner admits replies. |
| Images and files | Preview inline images and saved Codex generations. Upload photos or files as unchanged bytes. |
| Usage | Show native usage information when the connected account provides it. |

If only Goal appears, the current turn may have no structured plan. A list written
in a chat message stays in the transcript. For generated image previews, use Filo
0.5.1 or later with Agora 2.3.6 or later and keep the original output on the host.

The adapter checks application identity, account ownership and actual protocol
capabilities. It does not pin a Codex version or take over another writer.
Unavailable operations return explicit errors. Codex Desktop and Remote can
resolve the same verified command or file edit request once. Session grants,
secret input and unsupported prompts stay in Codex. See the
[Desktop controls and media contract](encrypted-public-api.md#desktop-controls-and-media).

## Codex CLI

Start Codex normally. Filo connects to the account's official shared daemon,
which must already be running under the selected user account. Filo never
starts or installs it; if the socket is missing, the source stays offline.

Filo verifies the local peer and native handshake, reads up to eight pages of loaded
IDs within one two-second discovery budget (240 IDs maximum), and follows only
main threads matched to a live terminal. It never resumes a thread just to observe it.
A terminal waiting for input stays online. Closing it or switching with `/new`
removes access to the old thread, including direct reads by ID. Use the native
`codex resume <id>` command to reopen an older conversation. Settings changes
require fresh confirmation for that task. Send, switch, resume and disconnect
were checked on 0.180.0. Model and effort readback were checked on 0.164.0.

A verified shared terminal can expose `codexControls` on both the source and
the current session. This supports idle compaction, permission presets, and
answers to supported requests delivered on that exact connection. Approvals
owned solely by another client stay there. The native runtime must confirm
permission changes or defer them to the next supported turn. CLI workspace
files linked by the assistant use the same bounded download path as Desktop,
without the external Desktop video-cache exception.

Older Filo-owned CLI tasks retain their existing controls only while their native
owner lives. Filo never revives them by ID. The `filo codex` launcher has been removed.

## Claude Code and Claude Desktop

Selecting either Claude client installs an observer Mod at
`~/.claude/skills/filo-observer` in the selected user's profile. No manual copy,
environment variable or plugin flag is needed. It talks to a private bridge on
`127.0.0.1:7438` using its own token file; Filo does not change Claude's
authentication, history or startup.

Requirements: terminal Claude Code **v2.1.287+**, or Desktop's embedded Claude
Code engine **v2.1.286+**. The Desktop app version and a separate CLI install do
not tell you the engine version. A source stays offline until a compatible native
session actually registers. After updating the Mod, restart running sessions so
they load it.

Behavior and limits:

- An active Mod may expose a pending native Bash, PowerShell, Write or Edit
  permission. Approve once or decline from the phone. The local dialog stays
  available. A local decision, source change or timeout closes the remote offer.
  This never adds a permission rule.
- Idle Send and running Insert use `submitted_observed` receipts without an exact
  public input linkage. Running Insert is delivered once through native tool-result
  context. Its `observed` receipt requires a settled engine request and exact API
  readback; it carries the turn ID and no invented message UUID.
- An expired target is rejected only before dispatch. An unconfirmed input blocks
  resend and is never replayed.
- Effort changes stay pending until the next native request confirms them.
- Mod sessions cannot change models: the Mod only sees configuration aliases, and
  Desktop's model menu comes from a catalog the Mod cannot read.
- Older history comes from the session transcript (text, thinking and tool pages).
  A reconnect can precede Claude Code's next history event. For a registered
  terminal, Filo checks for one exact session file and a matching native CLI
  record and working directory. Missing or conflicting evidence leaves the
  live view available until Claude supplies the path. A file alone never lists
  a terminal or enables control.
  Media and branch ancestry are not reconstructed, so it is not a complete
  transcript.
- Live legacy Claude Code executors use a separate stream-json connection with
  their own model catalog. They do not support steering, archive or service tiers,
  and they deny native approval requests.
- Accepted turns keep running if the Filo gateway or worker goes down.
- Use a native Linux session for the Linux integration. The Windows adapter does not reach into WSL.

## Windows configuration and status

The installer selects one or more [sources](agent-connection-architecture.md)
in the `sources` array. Omitting the array selects only Codex Desktop. CLI-only or
Claude-only setups do not start the Desktop auxiliary host. The selected account
is still stored as `desktopSid` for compatibility. Optional `codexDaemonSocket`
points at an existing daemon socket; the default is the official one under the
native home.

Every installed client stays listed in Agora while offline. Readiness is checked
per client: a running gateway or readable history does not mean the native client
is online. See the [integration architecture](agent-connection-architecture.md)
and [installer guide](windows-installer.md) for identity, bounds and
qualification details.

## Encrypted transport

Filo reuses [Conch](https://github.com/newo-ether/conch)'s Go encryption and HTTP
transport code as a regular Go module dependency, pinned in `go.mod` and verified
by `go.sum`. There is no separate Filo cryptographic implementation.

Public requests, responses, errors, event streams, images and raw uploads use the
authenticated encrypted channel. The shared implementation binds requests to their
method and target, authenticates response direction and status, and checks stream
sequence and termination. It rejects replay, tampering and plaintext downgrade.
Clients and servers must use matching protocol support; a failed mutation is never
automatically resent after reconnecting.

The access token remains the trust root. Encryption does not protect an already
compromised endpoint or prevent an attacker from blocking traffic. Private adapter
connections stay on authenticated loopback; they are not public compatibility
endpoints. On Windows, service secrets are restricted to administrators and SYSTEM, while
per-user adapter credentials remain accessible only to their intended account and
the service. See the [public API contract](encrypted-public-api.md).
