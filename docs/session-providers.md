# Opt-in session providers

The selected user's worker owns native I/O. Source selection never starts an
agent, opens a chat window, imports account cookies or changes a provider's
configuration. These preview sources require an existing opt-in endpoint.
Removing a configuration revokes access on subsequent reads. A configured
source without a usable endpoint stays visible as unavailable.

## CLI admission

Follow the [live-only CLI design](agent-connection-architecture.md#cli-sources-connect-only-to-live-sessions).
Bind each conversation to the open native client. Hide cold records even when
the same service exposes them for a desktop. Never create or resume a CLI
conversation as part of connection, browsing or sending.

## Common contract

Register a family, origin, capability ceiling and factory in `sourceProfiles`.
A `snapshotProvider` implements Scope, Catalog and Page. It returns native
session IDs and pagination cursors to the worker. The gateway seals cursors
and grants before returning them alongside session IDs. The common surface supplies
source-scoped bindings, paged reads, changes while subscribed, and refusal of
commands without an implementation. Add input, stop, rename, create, model or
control interfaces only where the owner can confirm the result. A ceiling
and a currently valid grant are both required. The gateway reuses the same
encrypted transport, identity checks, page budgets and routes for every source.

Use protocol 2 [source discovery](encrypted-public-api.md) and route by ID.
The compatibility list contains only the four legacy clients. Scope changes
invalidate cursors and bindings. Never retry an uncertain mutation automatically.

## Agora Desktop on Windows

The ordinary desktop instance and worker share a private, per-profile file
`%LOCALAPPDATA%\AgoraDesktop\filo-remote.key`. The desktop owner opts in with
32 cryptographically random binary bytes in this file before application
startup. Restrict access to the owner. Never reuse the key for another profile,
include it in a service configuration, or send it to the phone. Without the
file the application opens no listener. After rotation, restart the desktop
application to admit the new key. Selection grants access to the ordinary chat
catalog and the listed operations, independently of peer Sync Chat.

The transport uses a current-user-only named pipe with a fresh challenge on
each connection. The desktop reads the selected branch in pages of 48, projects
live text and accepts create, idle text send, exact-run stop, rename, model
selection and manual compaction. The runtime owns accepted turns. Repeating an
existing creation draft is refused. Tool approvals, rich media, active input
and individual reasoning controls are outside this preview.

## Local read-only endpoints on Windows

The private profile directory is `%LOCALAPPDATA%\Filo\providers`. The installer
only checks for the corresponding file. Example of the file shape for a local
test server, with a sample port and profile name

```json
{"port":4096,"profile":"isolated-test-1","tls":false}
```

Use a distinct opaque profile ID for each data store and change it whenever
the store behind an endpoint changes. The worker addresses only 127.0.0.1,
disables proxying and refuses redirects. For authenticated endpoints set
`tls` to true and use a trusted certificate valid for that address. Optional
`authorization` and `cookie` values are full header values. Protect the file
like credentials. No values are read from another application's login store.

* `opencode.json` requires the [OpenCode v2 API](https://opencode.ai/docs/build/api).
  Reads use GET /api/session and /api/session/{id}/message.
* `deepseek-harness.json` requires a [Session Controller](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/api/session-controller/README.md)
  RPC endpoint. Only session/list and session/page are used.

These providers expose paged user and assistant text. An active subscription
requests refreshes at one-second intervals. The worker never activates a cold
session or sends user input. Local HTTP tests use controlled responses.
Production provider versions, authentication and account switching require
separate qualification.
