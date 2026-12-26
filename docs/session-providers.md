# Native Remote sessions

Start the selected app or terminal as usual. Filo connects to the conversation
already open there. The Windows installer provisions the selected integrations
for one account in a single transaction. The user chooses the clients and
confirms. A new connection requires no Filo-specific launch command, endpoint,
provider login or API-key copy.

## Source discovery and authority

| Client | Source | Native owner | Actions in addition to live history |
| --- | --- | --- | --- |
| Agora Desktop | `agora-desktop` | DesktopRuntime in the user's open app | Send or queue, create, stop, rename, model, effort and tier where supported, compact, questions, approvals, file transfer and branch actions |
| OpenCode CLI | `opencode` | Active TUI route | Send, steer, stop, model and variant, rename, compact, questions, approvals and files |
| OpenCode Desktop | `opencode-desktop` | Running app and matching local service | CLI controls plus stored history, create, archive and restore |
| DeepSeek Harness CLI | `deepseek-harness` | Loaded agents in the CLI or web process | Send, steer, stop, model and reasoning level, rename, compact, permission mode, prompts and files |
| DeepSeek Harness Desktop | `deepseek-desktop` | Desktop Session Controller | CLI controls plus stored history and creation |
| Antigravity CLI | `antigravity-cli` | Running agy session with live presence | Idle input, exact stop, model selection, supported approvals and files |
| Antigravity Desktop | `antigravity-desktop` | Running Antigravity app hub | CLI controls plus desktop catalog and creation |

This table describes the implemented upper bounds. Each session's effective
grant governs the UI. Model availability and native account eligibility still
apply. See [the architecture](agent-connection-architecture.md) for the four
original integrations and [wire compatibility](encrypted-public-api.md)
for the versioned catalog. Use `GET /v1/info?sourceCatalog=2` to discover
all eleven sources on an updated installation.

## CLI admission

Follow the [live-only CLI design](agent-connection-architecture.md#cli-sources-connect-only-to-live-sessions).
A CLI session must already be open. Recheck the selected owner when listing,
reading, downloading, replying or sending. Closing or changing the active
session removes the old route. History alone cannot admit a CLI session.
Creation belongs to desktop sources whose owner explicitly supports it.

## Adding a provider

1. Register a family, origin, capability ceiling and factory in `sourceProfiles`.
   A `snapshotProvider` supplies the native scope, catalog and conversation
   page. Always return stable native session, message and turn IDs.
2. Implement only the optional command interfaces the native owner can
   confirm. The shared surface handles access binding, projections, receipts,
   events and unsupported operations. Route all requests through the same
   encrypted gateway and ordinary-user worker. Scope changes invalidate
   cursors, cached bodies, attachment grants and pending actions.
3. Keep native work in its original process. A queue acknowledgement carries
   `submitted_observed` and `submitted`. It can precede assignment of a turn.
   Correlate a later native user message by the echoed client ID. Never infer
   a match from text, position, a request ID or the last running turn.
   Stop requires the current native run. Never retry an uncertain mutation.
4. Include discovery, installation, upgrade, rollback and deselection tests.
   Verify the stock client before and after a Remote round trip, including
   a local follow-up in the same conversation. Use an isolated profile for
   destructive cases. Record where a native feature or an account limit
   prevented a live test.

## Windows integration details

### Agora Desktop

Setup provisions a per-profile 32-byte key at
`%LOCALAPPDATA%\AgoraDesktop\filo-remote.key`. The app watches for installation,
rotation and removal. The current-user pipe authenticates both endpoints with
fresh challenges. Keys remain local. Selecting Remote is independent of
Sync Chat. It does not enable peer sharing.

The owner pages the selected branch in groups of 48. It projects visible
answer, reasoning, tool and compact segments, pending questions, agent state,
the native queue and supported settings. Input uses the desktop mailbox and
composer media processing without consuming an open draft. Retries cannot
create a second chat for a previously admitted creation ID. Message actions
recheck the visible branch, graph revision, current run and target. Fork, edit,
regenerate, switch sibling and delete are offered only with a current grant.
Deletion of the entire conversation through a message action is refused.

### OpenCode

Setup installs a [TUI plugin](https://opencode.ai/docs/build/plugins/cli/)
for live terminal routes. The CLI source accepts exactly one owner per
session. The desktop source uses the running app and the local service record
under OpenCode's state directory. The worker verifies the service process,
loopback address, user and instance before using it. Both routes reuse the
same session projection and control logic. A background service alone grants
no CLI or desktop access.

### DeepSeek Harness

The installer adds its own entry to the user's `cordis.patch.yml` and
provisions separate CLI and desktop keys. The [Session Controller](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/api/session-controller/README.md)
plugin runs in the native host. It keeps desktop and terminal registries
separate and refuses requests after revocation. A running host can reload its
patch. Keep existing unrelated entries, comments and line endings on upgrade
and removal. Service processes owned by a different Windows account are outside
the selected profile.

### Antigravity

The worker resolves each product's own live endpoint and checks the local
listener against the native process and account. The CLI also requires an
active conversation lease. These sources use the running app's own model
access. Filo neither signs the user in nor transfers Google credentials.
A failed eligibility check can leave the catalog readable while generation
returns a provider error. Report that separately from local connectivity.

### Compatibility

An existing explicit desktop endpoint under
`%LOCALAPPDATA%\Filo\providers` (`opencode-desktop.json` or
`deepseek-desktop.json`) restricts that source to its older read-only
contract. Legacy terminal endpoint files cannot authorize access to stored
CLI history. No manual endpoint is required for a normal installation.
