# Shared encrypted public entry point

Use service.NewPublicServer for the public listener. NewServer remains an internal
application handler for authenticated private loopback executor connections and
application tests. Never expose the plain handler as a compatibility fallback.
The public gateway supports `0.0.0.0` (all IPv4 interfaces), loopback and explicit
tailnet IPv4 binding. Wildcard listening keeps the same authenticated encryption
requirements; a plaintext bearer request is still rejected. Private workers and
the Claude bridge remain authenticated loopback-only endpoints.

The crypto and encrypted HTTP packages come from the `github.com/newo-ether/conch`
Go module, pinned in go.mod and verified by go.sum. Do not fork the crypto or wire
protocol here; apply changes upstream, verify and tag them there, then bump the
module version. Upstream tests are retained in Conch.

The shared authentication middleware bounds each request body, aggregate active
readers, and the read deadline before authentication. The final HTTP listener must
also bound headers and header time, since a handler cannot limit headers it has not
yet received. Keep streaming write deadlines separate from command execution lifetime.
Both the encrypted public wrapper and private application handler refresh a 15-second
write deadline for each write/flush. A slow reader or flush failure must release the
stream's native attach lease and hub subscription. Public streams are limited to 64
per handler, with admission before native attachment and capacity reclaimed on close.
A long native operation receives no response-write deadline until output begins.

Client success requires authenticated `http_end` followed by HTTP response-body EOF.
Duplicate terminal frames, trailing frames and trailing garbage are rejected by the
shared Go and Android readers. No partial terminal marker authorizes a mutation retry.

`/v1/info` includes the process's `build` identity, independently of protocol version:
component (gateway/helper), source revision, modified state and source provenance. Ready records carry the same identity. Windows builds inject the
verified local source identity; dirty or unknown source never masquerades as a clean
release. Gateway and helper identity are reported by their own endpoints; health
checks do not introduce another native request.

The public wrapper and raw upload protocol passed isolated Go/Android interoperability.
These tests do not qualify native service assembly, production installation, real
native attachment consumption or Codex failure isolation. Complete those gates before
installing the strict Agora encrypted client. No production downgrade is supported.

## Tool payload budgets

Conversation pages are bounded at 3 MiB / 128 records; complete application
responses, private SSE page decoding and user-worker forwarding at 4 MiB. Tool previews limit decoded
leaves and reserialize complete JSON, including nested JSON strings; serialized
JSON is never prefix-cut. Extreme native snapshots fail closed at 64 MiB retained
state. Private Codex executor requests remain bounded at 1 MiB, while native
response packets use a separate 64 MiB hard rejection bound before tool projection.
These bounds preserve native records and do not change the encrypted
channel's 512 KiB request / 16 KiB response chunk sizes.

## Timestamp units

Session `updatedAt` uses integer Unix seconds, including create and rename responses.
Message and topology-node `timestamp` uses integer Unix milliseconds. A native event
without a proven timestamp uses JSON `null`; neither receipt time nor registration
time may substitute for native message time. Clients retain row order and identity
independently of timestamps and display unknown time without inventing a date.
The private Claude broker marks this format with `timestampVersion:1`. An upgraded
adapter converts an unversioned older broker's seconds on read without replacing
that broker or interrupting accepted work. Unknown time remains null across forwarding.

## Ordered source catalog and controls

A client supporting the split sources requests `GET /v1/info?sourceCatalog=2`.
An older service can ignore the optional query. For older callers the gateway
keeps the four original `adapters` and the ordered seven-source `sources`
projection with `extensions.sourceCatalog=1` when needed. Callers advertising
version 2 can also receive `extensions.sourceCatalog=2` with up to eleven
descriptors. This adds `opencode-desktop`, `deepseek-desktop`, `antigravity-cli`
and `antigravity-desktop`. All levels keep the same public protocol version 2.
Request `GET /v1/info?sourceCatalog=2&serviceInstances=1` to include the optional
`deepseek-service` descriptor (family `deepseek`, origin `service`). Both
parameters are required for that descriptor. Add `&elevatedTerminals=1` to
recognize `opencode-admin` (family `opencode`, origin `cli`). The same CLI selection
covers both routes. Present one OpenCode CLI list and preserve each row's
original adapter, scope, binding and notification identity. Without all three
parameters, the existing projections omit the administrator source. Discovery
flags only select a compatible response. The installed account and service
configuration determine access. Full catalogs have at most twelve entries. Service
controls require their own scope and binding. Only the system gateway has
an execution surface for these routes. DeepSeek Harness uses `deepseek-desktop` for its app and web profiles. Accept the
historical live-only `deepseek-harness` descriptor without reusing its binding
or granting creation on that route. The worker advertises only its own sources to the gateway.

The `adapters` projection retains the original four identities in relative order.
A new-only installation has no legacy Desktop routes. When a caller supports
none of the installed sources, its adapter list is empty. Clients validate
unique registered identities, catalog membership and the matching original projection.
A configured source can be unavailable. No other provider takes over its route.

Optional `capabilities.controls` has independent boolean `compact`, `permission`,
`answer` and `restore` grants. Explicit empty controls grant nothing. Pre-extension
Codex and Claude adapters translate their old flags at admission. Static, observed
and session grants intersect before dispatch. The original handler must also
implement that operation and validate current native ownership. An answer is
bound to its request and turn independently of active message delivery.

A source may publish `capabilities.permissionCatalog` with ordered `modes` and
an optional `default`. A menu uses the intersection of the source, session and
client-supported modes. The catalog grants no authority by itself. An explicit
empty list removes the menu. Codex supports `ask`, `guardian` and `full`.
DeepSeek Harness uses `read-only`, `ask` (native workspace write), `full`
(native full access) and `auto` (experimental auto review, only when enabled
by the owner). Older DeepSeek owners understand only `ask` and `full`.
A client must label options by family and never translate Guardian into Auto.

A session status may include `silentCompletion:true` for its exact
`completedTurnId`. Suppress only the reply notification for that completion.
Preserve the completed ID, any new active turn, unread state and pending
interactions. Older owners omit the field and clients default it to false.

The optional source capability `liveTerminalCatalog: true` means that the worker
already admitted only live terminal sessions. Display those rows even when empty,
ID-only, or titled `New Chat`. Refresh the roster even from an empty first page.
For legacy sources that could also serve saved libraries, require this flag to
apply terminal rules. A forwarding gateway advertises it only with matching
worker support. It carries no session authority, write permission or permission
to create sessions.

Only offer New Chat on a creation-capable source with an unambiguous owner,
a live nonempty model list and writable model settings. Select the native
default or a sole model. If several remain without a default, let the user
choose before sending. An offline or cached model list alone cannot authorize
creation. CLI routes attach only to running sessions.

For a compact item with a known end to its turn and no completion event,
project the unfinished item as `failed` or `stopped` using its existing ID.
Preserve explicit successful completions, including earlier compactions in the
same turn. Missing runtime data during a reconnect does not settle progress.

## Optional multi-source extension

Protocol 2 discovery may include `extensions: {"multiAdapter": 1}` and up to four
configured `adapters`: `codex-desktop`, `codex-cli`, `claude-code` and
`claude-desktop`. Each descriptor includes family, origin, availability, opaque
`nativeScopeId` and capabilities. Unavailable configured sources remain advertised.
A failed scope lookup never reuses an earlier verified account identity. Services
without Desktop use sessionMode `multi-source`; legacy `/v1/*` routes remain
Desktop and never follow source selection.

All source routes use `/v1/adapters/{adapterId}/...`, including catalog, history,
status, events, payloads, images, models, usage, settings, management and uploads.
A route's presence does not grant that operation to every source or session:

| Source | Control surface |
| --- | --- |
| `codex-desktop` | Verified native Desktop control and bounded history, subject to current owner capabilities |
| `codex-cli` | Loaded original sessions through the existing verified native daemon; live owner control and bounded history for online sessions; no creation |
| `claude-code` | Original Mod observation/request-effort/exact-turn Stop; existing Filo-owned native stream-json execution and its own runtime model catalog; no creation |
| `claude-desktop` | Code Mod observation/request-effort/Stop and bound native Rename; no external model catalog or model switching; no Chat or Cowork support |

Session, conversation and topology access metadata separates shared verified native
identity (`nativeScopeId`, `canonicalSessionRef`) from revocable control (`binding`,
capabilities). Shared canonical identity grants no permission on another access path.
Codex canonical identity is base64url(SHA256(JSON(["codex", scope, nativeSessionId]))).
Only verified account/store continuity allows shared drafts or unread records.

Fresh private-worker discovery can only narrow the configured capability ceiling.
A failed or malformed discovery discards earlier authority. Catalog access does not
admit execution. Codex Desktop catalog rows may grant native rename/archive with an
account/store and exact-row binding, without discovering an execution owner or
loading a follower. Send, Stop and settings require fresh execution access, with
scope verified before and after it. Per-session access can narrow those operations
as the owner and active execution change. Clients must use that access rather than
treating source-level capabilities as a session grant. Codex CLI session access retains
its source's read-only model and account-usage capabilities on both shared-daemon and
owned-task paths. Narrowing execution access must not suppress the catalog needed to
present the native model name and supported reasoning-effort choices.

Claude Desktop one-time permissions use the existing question and answer
shape. A native command hook can supply a prompt ID for a mounted session
when the Mod has yet to observe the turn. Treat this ID as opaque and use it
only with the matching request and current access. The hook request itself
travels on a private encrypted loopback channel with the observer token.
The public gateway never accepts hook submissions.

Claude Desktop Rename uses the same permission-preserving fixed native self
read/title mutation/self read sequence qualified by a real temporary rename and
restoration. Public source support still requires current per-session access,
exact registration binding, unchanged scope and a unique persisted engine/host
mapping. Only exact applied identity/title readback updates projected titles;
timeout, refusal, cancellation or changed mappings never project or replay the
requested title. Native title consent remains in Claude. Worker and encrypted
gateway tests exercise the public route. Native qualification requires a live,
registered Desktop Code session. See
[the capability evidence](claude-desktop-native-capabilities.md).

Codex Desktop catalog rows can report `active` or `idle` before a native
connection is attached. A loaded thread wins. Otherwise the newest indexed
turn supplies the hint, with an open turn accepted only within ten minutes of
its start or latest matching item. Missing or stale evidence stays unknown.
An active hint suppresses optimistic idle controls. Only a live binding can
authorize live operations. User history can include `attachmentNames` for
display without exposing a local path or granting access to file contents.

Existing-session mutations carry `accessBinding` in the encrypted JSON body. The
server removes it before parsing settings and validates the exact native scope and
operation-specific binding again at dispatch. Execution bindings also include the
owner/connection generation and turn; catalog management bindings grant no execution.
The gateway preserves the private worker's sealed binding and forwards one same-source
mutation with it; the worker independently validates its own binding before native
dispatch. An arbitrary HTTP header is not a transport for this field: the unchanged Conch
encrypted envelope forwards only method, path, contentType and body. Pending input,
Stop or settings never switch sources or replay when an owner changes.

All terminal sources advertise `create:false` at the gateway and private worker.
For `codex-cli`, `claude-code`, `opencode` and `antigravity-cli`, a scoped
`POST /v1/adapters/{id}/sessions` returns HTTP 501 before native dispatch.
This also applies to the historical live-only `deepseek-harness` descriptor.
Existing admitted sessions and previously accepted work retain their controls
and native lifetime. See
[terminal admission](agent-connection-architecture.md#cli-sources-connect-only-to-live-sessions).

Create (where supported) and upload initialization carry the captured descriptor's
`nativeScopeId` in encrypted JSON. The server independently captures fresh scope,
compares it before admission, removes the field and propagates a local scope validator to final native
dispatch. Private creation forwarding carries the captured scope in JSON and
reconstructs its own validator; a Go context does not cross HTTP. Creation also
requires the first message and `clientId`; source selection never creates an empty
session. Subsequent upload chunks/completion and attachment IDs use authenticated
source/scope tokens. History and catalog cursors are source/scope/session sealed;
payload revisions and caches are source/scope qualified. Payload, upload, image and
event budgets remain shared across the whole device. Filo-owned Codex CLI and
Claude Code sessions accept raw attachments when their fresh access permits input.
Claude upload access also requires a native private-directory grant; old brokers
and their sessions retain their original permissions during upgrades.

A verified shared CLI source and its current live session can both advertise
`codexControls: true`. Require both grants before using the same permission,
idle compact and answer routes described below on `codex-cli`. The native
request must reach that exact connection. An absent flag grants no CLI control
extension. Existing Desktop clients keep their original routes. Archived Claude
Desktop catalog rows with archive access accept `unarchive` and return
`unarchived: true`. Claude Code exposes bounded session statuses using Mod or
executor turn identities. Do not infer completion from an idle status alone.

Filo-owned CLI tasks support idle Send, native active-turn steering, exact-turn
Stop and native-supported model, effort and service-tier settings. Normally
launched CLI sessions use only the already-running verified official shared
daemon. Loaded IDs also require a matching live terminal. After terminal exit,
a thread switch or executor retirement, deny history, status, subscriptions and
writes even for a known ID. Filo never starts the daemon, replaces a native
launcher or allocates an executor to recover a retired session.
Source-level CLI models and account usage use a
disposable native stdio app-server without thread or turn operations, independent
of any existing CLI daemon. Each read verifies native account/store identity and
current source scope; it cannot acquire a writer or establish online state.
Filo-owned CLI tasks also support native rename and archive; Claude Code supports
native rename but not archive.
CLI settings success requires fresh same-task native applied evidence; an empty
acknowledgment alone returns `native_error` with an unconfirmed outcome and is
never replayed. Real qualification on Codex CLI 0.147.0 observed that limitation:
no settings notification arrived, and the native protocol offered no independent
read-only current-thread settings query. Model and effort update confirmation
remain unqualified on that runtime.

Filo-owned Claude Code sessions support idle Send, Stop, rename, raw attachments,
model selection and effort settings. Effort success requires matching native
`get_settings` applied readback. Active steering, archive and service-tier controls
are unsupported. Model update success is the native `set_model` acknowledgment;
the effective runtime model
remains unknown until the next native `system/init` readback. Stop succeeds only
after the matching interrupt acknowledgment and terminal result for the same
admitted execution. Claude `filo.claude.execution.*` values in turn fields are Filo
correlation IDs, not native turn IDs. The replayed native input UUID is retained in
`inputReceipts[].messageId` (`InputReceipt.MessageID`). A receipt proves input
acceptance, while runtime terminal evidence settles completion.

Claude owned stream-json sessions project bounded live partial assistant text,
thinking, tool-use arguments and matched tool results. Thinking and tool rows use
`activity` and require an activity-enabled read (`includeActivity=true` on the
conversation route). Partial notifications require native message identity; tool
rows require a native tool-use ID, and tool results update only that exact tool in
the admitted execution. A stream-event UUID cannot stand in for a missing native
message ID; rows lacking the required native identity are not published. Display
block IDs may add a block index while retaining the native identity separately.
Child/subagent events with `parent_tool_use_id` are excluded from the parent
projection. Thinking signatures and redacted thinking are not public text. The
native projection retains at most 128 rows and 8 MiB per session. Ordinary text rows
are capped at 24 KiB serialized; tool rows at 2 MiB including JSON escaping. Tool
arguments/results are parsed before leaf strings are bounded (256 KiB text target,
384 KiB serialized field). Original Mod observation uses a 3 MiB event batch,
4 MiB bridge body and 96 events / 8 Mi UTF-16 queue units. Oldest rows are evicted
to stay within the window. Oversized rows are
omitted as whole rows, not exposed as apparently complete truncated suffixes.
These windows are not a complete or durable native transcript. Source-level
Claude Code model reads use the selected CLI runtime's disposable
stream-json initialization to read metadata without a user message, session
creation or execution broker. Mod configuration aliases never override that
catalog. Native IDs, labels and effort metadata are preserved; exact duplicate
IDs retain their first entry. Each read verifies source scope and closes only its
own task-free input. Neither Claude source advertises account usage.

Media output rows remain unsupported. The owned executor denies native approval
requests. Original or unknown native sessions gain no control from a shared ID or
readable history. Source-matching Mod registration independently admits bounded
text observation, current model, observed main-loop request
effort and exact-turn Stop. On either Claude Mod route, require
`controls.answer` and the current `runtime.question`. The existing answer
route accepts one `decision` of `allow-once` or `deny` for a supported native
command or file change. Match the current binding, turn and request. No rule
updates, rewritten tool arguments or answers to a different prompt are allowed.
The native UI keeps control when the remote offer expires.
Mod `config.list` choices are unresolved configuration
aliases, not provider-ready model IDs. Mod sessions advertise `models:false` and
only `effort` in settings; model updates are refused before dispatch. Desktop's
model route returns HTTP 501 rather than borrowing the CLI catalog. Effort remains
independent of model catalog availability. Live observation starts at registration.
A source-bound lifecycle transcript path also permits bounded older text, thinking
and tool calls. An existing Desktop registration without that event may discover the
same transcript only through the exact persisted native host/engine mapping and one
unique engine-UUID JSONL in the selected projects store. Discovery scans at most 1024
project entries and does not create a registration, infer runtime or grant control.
Text/thinking preserve native UUIDs; a tool row uses native
`tool_use.id` as its ID/nativeID and the assistant UUID as its group, without an
invented turn. Only a qualified earlier call and matching user `tool_result` join;
results do not create separate rows. Matched `is_error` determines failed/succeeded;
missing or ambiguous results leave unknown state. Thinking/tools require an
activity-enabled read, and signatures/redacted data stay private. Source pages
scan at most 8 MiB and emit at most 128 rows / 3 MiB; matching may inspect at most
8 MiB of newer bytes toward the signed fixed snapshot end. Results outside that
bounded lookup stay unknown. Tool fields share the decoded JSON preview budgets.
History does not reconstruct media or branch ancestry. An unavailable initial
transcript preserves the live window; old history cursors fail explicitly and
appends cannot supply results to an older snapshot. History grants no runtime or
control authority. Stop is bound to that live
registration and exact turn, delivered once, and requires both its matching command
result and same-turn native completion. Registration loss or an uncertain outcome
never causes replay. Native authentication and configuration remain untouched.

Original Claude Mod inputs use `kind: "submitted_observed"` on Send and bounded
`inputReceipts`. `state: "submitted"` means the native command accepted the
prompt into the native queue, the same queue the terminal uses when the user
types while Claude works. A prompt the engine has not dequeued stays queued and
is listed in `queued` until the engine takes it. Idle Send requires a new
same-registration native user item or turn after submission, full content
equality and a matching command observation. It carries the available native
`messageId` or `turnId`, never an invented exact linkage. A 10-second
observation timeout yields `unconfirmed`; only a repeated client ID is refused,
a fresh user send is never a replay and no uncertain command is resent. Rejected
calls remain rejected.

Running Insert travels through the same native prompt queue, identical to
pressing Enter in the terminal. When the running turn still has further steps,
the engine absorbs the prompt into the current turn; the receipt becomes
`observed` with the running turn ID and Filo projects the prompt once as the
user's message under Filo's own command identity, without inventing a native
row UUID. When the running turn has no further step, the engine starts the
prompt as the next turn; the receipt becomes `observed` with that new turn ID
and an empty `messageId`. An engine drop is an immediate refusal carried by the
command result. Neither an absorbed nor a next-turn prompt can alter an
in-flight request or start another request after completion.

Mod effort changes are session-local choices for subsequent main turns,
not persistent native configuration writes. `runtime.settingsChange` contains the
command `id`, `requested`, and `state: "pending" | "confirmed" | "failed"`.
ACK stays pending. Confirmation requires the settled engine/core `turn.step`
trace's actual request and a native response; mismatch reports `actualModel`,
`actualEffort` and `turnId`. Missing evidence stays pending. Named effort choices
are allowed request API values, not a per-model capability promise. Current-turn
requests and child agents are unchanged. Actual Desktop Code loading, running
Insert and input/settings/failure-isolation qualification remain separate gates.
Terminal stream-json input queueing does not qualify `native-steer`.
These source-specific limits do not provide full Codex Desktop capability parity.

Independent CLI execution runners and the Claude broker retain accepted turns
when their adapter client closes. Client `Close` does not stop native execution.
This does not qualify killed gateway/worker isolation or promise broker process
death recovery. Fixtures, builds and client-close checks do not by themselves
qualify native runtime equivalence, installation or full failure isolation.

## Background interactions

An authenticated `GET /v1/interactions` on a multi-source gateway returns a single object
with a `sources` array in configured order. Each live-capable source has `id`,
`nativeScopeId` when verified, and a `pending` array. Each entry identifies one session
and opaque event with `sessionId`, `eventId`, and optional `approval: true`. The default
event kind is a question. Neither the query nor the notification grants access to answer.
Open the normal source-scoped session and verify its current prompt and binding to reply.

No prompt text, command arguments, native request handles, paths, titles or session grants
are part of the public response. Event identity covers source, scope, session and request.
A Codex owner replay uses its native turn, item and approval identity as a private
deduplication hint. Only a fresh connection-local nonce authorizes a reply. A deferred
question can still be present when the owner has no active turn. Use the live
owner roster where supported. Agora's optional private `info` field `includeInteractions`
asks for a sparse `statuses` array and older owners fall back to catalog metadata. CLI
discovery remains live-only and cannot launch or resume an offline session.

Allow one in-flight reader per source. After four seconds, return available results and
mark incomplete sources with `partial: true`. An unfinished read cannot dismiss an
existing alert. The same rule applies to a failed request, a repeated cursor or a bounded
catalog that exceeds 32 pages or 256 alerts per source. Older gateways can be read through
their scoped catalog and status API in batches of at most 12 session IDs.

## Agora Desktop queue and compact details

On the `agora-desktop` adapter a queued row may include `removable: true`.
Absence means the row cannot be withdrawn. For that row only, send
`POST /v1/adapters/agora-desktop/sessions/{id}/queue-remove` with a JSON
object containing exactly `accessBinding` and `queueId`. Use the current
session binding and the opaque row ID. Require live access and the native
steering capability. The active turn ID and the client's submission ID
do not identify the queue row. The owner checks visibility, origin and
claim state atomically. A successful reply contains `accepted: true`.
On a lost reply reread the queue. Never repeat a mutation by text or index.

An assistant compaction marker may include a `compactDetail` string. The
corresponding lazy node sets `hasCompactDetail` and changes revision when
the summary changes. Ordinary `text` remains empty and `textLength` stays
zero. Fetch the detail with the existing session-bound payload path.
Other adapters retain their existing compact markers. These extensions
are optional for both old clients and old owners.

## Session composer

The optional `controls.composer` grant on a source and a conversation allows
the same settings queue to carry model-specific controls. Use the optional
`runtime.composer` for a selected model or `model.composer` for a draft.
Unsupported switches are absent. Reasoning and tier IDs still use the existing
`effort` and `serviceTier` fields. An explicit tier named `default` and a disabled
tier (null) are distinct when the native runtime reports both.

Within a scoped adapter, read `GET /v1/composer-tools?model=…&sessionId=…` on
demand. Omit the session only for a creatable draft. This read returns group
availability, display names, descriptions and token estimates. It conveys no
permission to run tools. Keep schemas, prompts and endpoint settings private.

A present `composer.systemPromptId` means this source can select a saved system
prompt. An empty string inherits the computer's global default. Omission in a
patch preserves the current selection. Only the native owner resolves the ID
and applies it to the conversation. A deleted or conflicted choice must be
replaced before use.

Use `POST /v1/composer-preview` under the same scoped adapter for a read-only
preview. Include `nativeScopeId` and `settings`. A draft sends its chosen model
and any first-send overrides. An existing chat also sends its `sessionId` and
`accessBinding` and limits `settings` to the current model. The response has
`model`, `prompts` containing IDs and titles, and an optional
`activeSystemPromptId` for the global default. A draft may additionally receive
`contextWindow`, `contextTokens` and `contextBreakdown` from one native estimate
with zero message tokens. Discard the sample when the binding, model or draft
changes. No chat, completion, upload or prompt body is involved.

The optional `composer` patch inside session settings names `expectedModel` and
changes only supplied controls. Budget, provider switches, Web Search, Shell,
individual group changes and the complete six nullable generation parameters
are validated at both boundaries. A write uses the original access binding or
a scoped create. The native owner checks the selected model, tool availability
and idle requirement for advanced changes again. Confirm by reading that same
conversation. Never change global settings. Older clients and sources retain
the original three settings. An optional `runtime.contextBreakdown` supplies
system, tools, messages and Compact policy from the same sample as the total.

## Pending Desktop questions

An active Codex Desktop runtime can include a `question` with an opaque `id`,
the current `turnId` and ordered `questions`. Each item carries an `id`, a
`question`, an optional `header` and optional label/description pairs in
`options`. Only the current authenticated native owner may publish this card.
Historical tool text, secret input and grants that persist beyond one request are excluded.

Use `POST /v1/adapters/codex-desktop/sessions/{id}/answer` with the current
`accessBinding`, the opaque `requestId`, the exact `turnId` and an `answers`
object keyed by all question IDs. Each value is a string array. An empty
array skips that item. The server rechecks the owner and turn before replying
to the original native request. Discard a resolved or superseded card and
refresh on an uncertain outcome. Never replay an answer as a chat message.

A structured async agent question arrives as a completed agentMessage with async
delivery and typed questions. It has no waiting RPC. Project the same Ask User
card and bind its nonce to the exact loaded turn. A submitted answer uses the
native async question reply envelope in one turn/steer with expectedTurnId.
Skipping all questions closes this card locally without a steer. Never interpret
ordinary agent text or older history as a new pending question.

A runtime can include a structured plan of content/status rows and a thread
goal with objective and status. Only a matching turn plan is shown. New turns
replace the checklist, while the goal persists until cleared. Both are optional
and read-only. The initial goal read uses the existing loaded Desktop owner.

Codex imageGeneration and image_gen.generation extension events expose a generated
image through the revision-bound tool image endpoint when the native item has a
successful savedPath. Embedded result bytes and input image paths stay private.

Codex assistant Markdown previews support workspace-relative PNG, JPEG,
GIF and WebP images. Plain inline links to those images can supply a preview
when there is no explicit image for the same destination. The selected worker
resolves the reference within the thread's catalog working directory using
a confined open. The gateway sends only the message identity, revision and
image index to the worker. The working directory stays out of message payloads.

## Desktop controls and media

Codex Desktop desktop-owner and executor connections can project command or
file approvals on the active question channel. An approval carries
`approval=commandExecution` or `fileChange`. The sole answer key is
`decision`, with one value of `allow-once` or `deny`. When the original
request offers cancellation without decline, `cancelTurn:true` replaces
`deny` with the explicit `cancel-turn` choice. Only an original RPC
can create a pending approval. A new turn, lost connection or native
resolution invalidates it. Full-session grants, including `grantRoot`,
remain on Desktop. Status queries expose only the opaque request ID and a
boolean indicating approval.

An approval may include a display-only `approvalTool` object with `name` and
`arguments` for the exact pending operation. Common projections are `shell_exec`
(command and options), `file_write` (path and content), `file_edit` (path,
old_string, new_string and optional replace_all) and `file_multi_edit` (path
and ordered edits). Keep additional permission details visible. If unavailable
or unknown, show the original question. Only the owning session, turn, request
and decision are submitted. Never echo a preview as tool input or approval
authority. Notification feeds exclude tool arguments and content.

Bound sessions accept POST actions `compact` (idle only) and `permission`
(with `mode` set to `ask`, `guardian` or `full`). The same presets are
available through the optional `permission` property on scoped Desktop creation.
Map them to the respective native profile, approval policy and reviewer as
one request. Only a structured `thread_settings_require_turn_start` refusal
can defer a mode to the next turn on this connection. Runtime projects
`compacting`, `permission` and `pendingPermission` when known.

On initial creation, validate drafted model settings before opening the
thread and pass them on the first turn. Once native acceptance is confirmed,
an unnamed thread can receive a short title from the first line through
`thread/name/set`. Title failure does not change the send outcome.

Message `phase` preserves native commentary and final answers. The latest
observed item updates its original slot within the same assistant run.
Catalog rows can carry `parentId` and `agentName` for native thread spawns.
With activity enabled, Codex messages and nodes may carry `compaction`
(`running`, `completed`, `failed` or `stopped`). Each is an ordered assistant
item with empty text, keyed by the native item ID even within the same turn.
No summary or replacement history is exposed. The runtime compacting flag
describes current progress only.

The latest activity-enabled page may include `agents`, up to 256 direct
unarchived child thread IDs and names in creation order. This parent-scoped
index is independent of catalog pagination. Missing metadata permits a fallback
to catalog parent links. An empty array means there are no children. Each
child requires its own scoped session read and access binding.

Metadata GET and paged SSE support `toolDetails=lazy`. The outer projection
shortens fields larger than 4 KiB and marks the activity `deferred`. Resolve
the original bounded activity via the scoped payload route and its revision.

For Agora Desktop, shortened JSON tool results and structured results can
retain display hints on the object or its direct `result` envelope.
`_previewArraySizes` maps each present result array to its length, including
zero. Supported keys are `results`, `matches`, `files`, `messages`,
`conversations`, `tasks`, `jobs`, `devices`, `servers`, `tools` and `answers`.
`_previewAnsweredCount` counts entries in `answers` with boolean `answered`
equal to true. The gateway derives both hints from the complete arrays
before omitting their contents. An absent hint means unknown. Prefer full
arrays when available and never interpret a text prefix as a complete list.
Short scalar fields can include `returned`, `questions`, `answered`, the
conversation title for conversation reads and `delivery` for `ask_user`.
These hints are for display only. They do not affect history, native tool
calls, pending prompts, permissions, revisions or the 4 KiB preview limit.

Codex Desktop and CLI answers may include indexed `artifacts` entries with a
name and MIME. CLI reads are limited to the original native workspace. Only
Desktop may use the external video-cache exception below.
An audio or video embed can also carry its existing Markdown destination as
`inlineLink` for placement. It occupies no image slot. A browser completion
directive supplies a display title only and cannot authorize file access.
Use the same authenticated image selector and `artifact=true` for a document,
video, audio or HTML preview. Standalone media links also carry `inlineLink`.
Opting into `artifactSize=true` adds the plaintext byte count as a `size` media-type
parameter inside the encrypted response. Readers still verify the terminal frame.
Only native Markdown destinations inside the session workspace qualify, with one
Windows exception for a directly referenced file in the user worker's
`%LOCALAPPDATA%/AgoraDesktop/markdown-media/received-<sha256>.mp4`. Recheck the
message slot, opened path, regular single-link file and SHA-256 before serving
from the same write-locked handle. The user worker enforces containment at open,
a fixed extension list, a 128 MiB file limit and a 2 MiB HTML limit.

### Scoped conversation bodies

An authenticated descriptor with `bodyHistory: true` supports GET on its
existing scoped session URL with `bodyRoles=user,assistant` (or one role)
and optional `bodyLimit` (1–20, default 8). This projection grants no access.
It reads only current-branch history through the scoped reader with activity
off. Check session access on every native page. Reject a change of owner,
binding or history permission, and reject conflicting display options.
Only visible nonblank user and final assistant text counts. Omit tools,
reasoning, commentary, errors, compaction, queued input, metadata and receipts.

Scan newest first for at most 16 native pages. Return chronological
`messages`, empty `queued`, `access`, canonical `bodyRoles`, `scanLimited`
and nullable `nextCursor`. Stop at 4000 code points per message and 32 KiB
for the serialized message array. Report truncation via `textContinues`.
A signed continuation binds adapter, scope, session, grant, role set and
native position plus the first unconsumed identity when inside a page.
Only null ends the available history. A scan limit returns a continuation
even when no body matched. Preserve source historyMode separately. Unadvertised
servers use ordinary history with client-side filtering. Never retry a
failed negotiated request as a full timeline read.

For complete source rows longer than 4000 code points, optional
`textCursors[messageId]` resumes the same message via the same scoped
GET cursor and roles. It verifies the authorized current-branch row, turn,
full revision and byte boundary on each request. A changed or missing row
fails closed. Never issue a continuation for an incomplete fragment.
Positive native message timestamps use Unix milliseconds. Codex turn
start times are not message creation times and are omitted by the tool.

For user bodies only, preserve native client and turn identity for local
receipt correlation. These fields do not assert human authorship or a device
or agent name. No receipt journal or tool details accompany the page.

Optional bodyQuery on body history is a case-insensitive literal
substring of 1–100 code points. Search each eligible row before truncation.
Include bodySearch=true in the response, bind cursors to the query digest
and return the first matching excerpt (up to 240 code points) per message,
without continuation tokens. Apply the same access and scan limits.
