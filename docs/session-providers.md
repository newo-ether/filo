# Native Remote sessions

Start the selected app or terminal as usual. Filo connects to the conversation
already open there. The Windows installer provisions the selected integrations
for one account in a single transaction. The user chooses the clients and
confirms. A new connection requires no Filo-specific launch command, endpoint,
provider login or API-key copy.

## Source discovery and authority

| Client | Source | Native owner | Actions in addition to live history |
| --- | --- | --- | --- |
| Agora Desktop | `agora-desktop` | DesktopRuntime in the user's open app | Send or queue, withdraw a waiting manual message, create, stop, rename, model, effort and tier where supported, compact, questions, approvals, file transfer and branch actions |
| OpenCode CLI | `opencode` | Active TUI route | Send, steer, stop, model and variant, rename, compact, questions, approvals and files |
| OpenCode CLI on Windows | `opencode-admin` | Same CLI selection and account, verified elevated live terminal | Same native terminal operations and scoped uploads with an independent binding. No creation or gateway file browsing. |
| OpenCode Desktop | `opencode-desktop` | Running app and matching local service | CLI controls plus stored history, create, archive and restore |
| DeepSeek Harness | `deepseek-desktop` | Native Session Controller in the app or web interface | Stored history, create, send, steer, stop, model and reasoning level, rename, compact, permission mode, prompts and files |
| Antigravity CLI | `antigravity-cli` | Running agy session with live presence | Idle input, exact stop, model and effort, supported approvals and files |
| Antigravity Desktop | `antigravity-desktop` | Running Antigravity app hub | CLI controls plus desktop catalog and creation |

This table describes the implemented upper bounds. Each session's effective
grant governs the UI. Model availability and native account eligibility still
apply. See [the architecture](agent-connection-architecture.md) for the four
original integrations and [wire compatibility](encrypted-public-api.md)
for the versioned catalog. Use `GET /v1/info?sourceCatalog=2` to discover
the ten ordinary sources. Add `&serviceInstances=1` to opt into service profiles.
Include `&elevatedTerminals=1` as well when the caller recognizes the Windows [administrator terminal](windows-installer.md#administrator-terminals).

## CLI admission

Follow the [live-only CLI design](agent-connection-architecture.md#cli-sources-connect-only-to-live-sessions).
A CLI session must already be open. Recheck the selected owner when listing,
reading, downloading, replying or sending. Closing or changing the active
session removes the old route. History alone cannot admit a CLI session.
Creation belongs to desktop sources whose owner explicitly supports it.

An idle prompt counts as live. Include the current native session even if its
title is blank or `New Chat`, it has no messages, or the user just selected it
with `/resume`. A home screen with no session ID has no route to list. Identify
the terminal by its native owner, independent of the terminal program, login
session or parent shell. A connected SSH terminal and a detached tmux pane
qualify while the harness is still open. Ctrl+C removes the route if it exits
the harness. Interrupting a turn while staying at the prompt keeps it online.
Normal detach removes the route. A lost Claude Mod connection can take up to
the 15-second lease to expire. Older Mods use the lease for session switches
until the terminal loads the new hook.

## Session lists and context meters

In desktop and service libraries, hide a draft only when the native owner can establish it has no conversation.
Keep the cursor of a filtered page. Keep the native route available to a
create operation until the first prompt arrives. A title such as `New Chat`,
an empty title, a missing path or zero billed tokens alone cannot establish
that a chat is empty. Check prompts, turns, attachments and live activity.
For Codex history, corroborate empty thread metadata (including nullable
preview fields) against the turn and item indexes. A missing index leaves a
candidate visible. CLI discovery skips the turn-summary probe. OpenCode Desktop checks
one message only on sessions without a usage sample or a busy/idle edge.
DeepSeek Harness supplies a blank flag, with queue, parent and interaction
checks. Agora Desktop filters before applying the native list limit.

`runtime.contextTokens` is the owner's latest prompt occupancy.
`runtime.contextWindow` is optional. A count without a limit is valid on the wire.
Agora hides the context control unless both usage and a positive limit
are available.
The source of those measurements varies by provider.

| Native source | Measurement |
| --- | --- |
| Agora Desktop, Codex Desktop and Codex CLI | Native runtime or recorded turn measurement for the selected conversation |
| Claude Code and Claude Desktop | Live engine usage. A cold Desktop transcript can supply uncached, read and newly cached input for its last matching response. It carries no negotiated limit. |
| OpenCode CLI and Desktop | Most recent assistant input, output, reasoning and both cache buckets, with the selected provider and model's context limit. A completed compaction clears the sample. |
| DeepSeek Harness | Current session's `contextPressure` projection and its window. This requires a detail read. |
| Antigravity CLI and Desktop | Native model usage and the last user configuration's checkpoint limit when present. A standalone terminal transcript supplies only a count. |

Never fill a missing number from the model name, cumulative billing, an older
page, another profile or another session. Keep message-specific usage separate.
A failed optional measurement must leave the conversation readable.

For active turns, preserve the owner's actual run status independently of
the input indicator. DeepSeek, OpenCode and Antigravity require a projected
user message on the active turn before reporting `activeTurnHasUserMessage`.
Filo retains that evidence when splitting a large response across pages.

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

The common message and lazy node can carry a resolved `modelName` label and an
optional `tokenUsage` object. Its counters and generation duration describe
one native model message. Never substitute a turn or session context sample,
or forward raw provider responses. Keep missing values absent, including cache
hits and duration. Changes to these fields invalidate lazy payload revisions.
Agora Desktop attaches usage to the last visible part, once per message.

The owner pages the selected branch in groups of 48. It projects visible
answer, reasoning, tool and compact segments, pending questions, agent state,
the native queue and supported settings. Input uses the desktop mailbox and
composer media processing without consuming an open draft. Retries cannot
create a second chat for a previously admitted creation ID. Message actions
recheck the visible branch, graph revision, current run and target. Fork, edit,
regenerate, switch sibling and delete require a current grant. A client can
keep ordinary toolbar positions visible but disabled during a run.
Each idle agent chat uses its own grants and mailbox. An accepted sibling switch
may return the selected native anchor as `targetMessageId`, so a client can wait
for the exact branch and settle its layout before revealing it. Earlier owners may
omit the anchor. Queued inputs preserve their order, stable ID and optional
`attachmentCount` through page and topology reads. Only the selected owner
can mark a waiting manual row `removable`. The mailbox rechecks eligibility
at execution. A claimed row can remain visible without a remove button
until its user message is durable. Never retract a run by matching text.

Compact markers retain empty ordinary text. A versioned detail carries
only the summary visible in the desktop sheet and any display failure.
Sample usage from the selected desktop path, including the live checkpoint.
A compact boundary invalidates the previous sample even when the same turn
immediately resumes. A count-only change must reach existing subscribers.

The selected tail can also grant `forkConversation` for the top menu. That
operation clones the entire selected path, including any final protocol rows.
The per-message `fork` still stops at its chosen answer. Both return a new
session ID and require the same current binding and graph revision.
Deletion of the entire conversation through a message action is refused.

### OpenCode

Setup installs a [TUI plugin](https://opencode.ai/docs/build/plugins/cli/)
for live terminal routes. The CLI source accepts exactly one owner per
session. Match the pipe or local socket peer to the selected account and
process lifetime. The plugin retries a failed registration for the same route,
even while the prompt stays idle. The desktop source uses the running app and the local service record
under OpenCode's state directory. The worker verifies the service process,
loopback address, user and instance before using it. Both routes reuse the
same session projection and control logic. A background service alone grants
no CLI or desktop access.

### DeepSeek Harness

Choose `deepseek-harness` once. The installer adds one entry to the user's
`cordis.patch.yml` and provisions one key. The [Session Controller](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/api/session-controller/README.md)
plugin registers only the native app and web profiles. It can reload the patch
while running. If both interfaces share a store, prefer the active owner of a
conversation, then a loaded agent. With conflicting owners, omit the row.
Preserve unrelated entries, comments and line endings during upgrades and
removal. With no loaded owner, prefer the native app when a web instance exposes
the same library. Never combine independent stores or borrow authority across
bindings. A new conversation requires a single unambiguous store.

The explicit [Windows service option](windows-installer.md#deepseek-harness-service)
uses `deepseek-service` with the same Session Controller protocol and a separate
protected installation. It supports native history, create, send, steer, stop,
rename, model, effort, compact, permissions and questions. Keep user file
transfer separate. Other services and unrecognized process owners are ignored.

### Antigravity

The worker resolves each product's own live endpoint and checks the local
listener against the native process and account. The CLI also requires a
live owner. On Linux, an independent agy terminal with a verified same-user
process, start time and exclusively locked presence file exposes a read-only
view of that open transcript. Closing the terminal invalidates the binding.
The native hub is required for control operations. In Enterprise Gateway
mode, agy 1.6.4 runs a standalone CLI and disables its shared server.
The Desktop app still publishes its own hub. Neither a desktop session
nor a saved terminal transcript grants access to control the other client.

Filo uses the running app's model access. It leaves sign-in, provider
configuration and account verification to the original client.
A failed eligibility check can leave the catalog readable while generation
returns a provider error. Report that separately from local connectivity.
The Desktop login page itself opens a hub. A single destination also needs a
usable native model catalog for Create. If its model probe fails, the next
descriptor withdraws Create, Models and model settings. History remains
readable and existing turns keep Stop and eligible decisions. See
[Linux Remote verification](linux-remote-verification.md).

For both transports, add cache reads to uncached input once. Thinking
is already part of output. Use the message's own model and generation
timestamps when present. Skip missing or invalid usage without dropping
the message. Resolve the current approval and turn from the same bounded
tail for the chat, background interaction reader and answer operation.

Both catalogs fold recognized trailing effort labels into the model's
`reasoningEfforts`. Keep unrelated parenthetical text. Expose only the
available ticks per model. Setting a tick selects its exact native plan alias
on the next Remote turn. Read the last user plan for the active settings and
project a pending selection separately until it is consumed. A legacy client
can still send a previously cached variant ID. The change applies to the
next input sent through Remote. A message sent directly from the native UI
uses that UI's selection. Remote then displays the plan for that message.
This keeps the account defaults and other conversations intact.

To check a new build, open a disposable native conversation with at least
one exchange and no other profiles of that source active. Set
`FILO_TEST_NATIVE_SOURCE` to `antigravity-cli` or `antigravity-desktop`,
`FILO_TEST_NATIVE_SESSION` to its ID, and both `FILO_TEST_NATIVE_DISPOSABLE`
and `FILO_TEST_NATIVE_EFFORT_MATRIX` to `1` in the test process. Run
`go test -count=1 -v ./internal/service -run '^TestNativeSessionThroughPrivateWorker$'`.
The test walks the encrypted model catalog, posts model and effort changes,
checks pending readback and resolves every selection to the exact native
plan. It sends no generation requests. Verify an actual response separately,
then follow up through the native client and check the resulting effort.

### Compatibility

An existing explicit desktop endpoint under
`%LOCALAPPDATA%\Filo\providers` (`opencode-desktop.json` or
`deepseek-desktop.json`) restricts that source to its older read-only
contract. Legacy terminal endpoint files cannot authorize access to stored
CLI history. No manual endpoint is required for a normal installation.
