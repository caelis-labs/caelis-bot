# Architecture

[Product](product.md) defines the user-facing boundaries. [Development](development.md)
records commands and verification limits; [release](release.md) owns distribution gates.

## Assembly and ownership

```text
native desktop / headless → internal/app → backend.Service → adapter → native Runtime
                            ├── Bot identity, Notebook, tasks, schedules
                            ├── channels, peer connections, plugins
renderer / browser → typed product operations and snapshots
```

| Owner | Responsibility |
| --- | --- |
| `internal/desktop` | Native windows, menu bar/tray, focus, geometry, permissions, capture, input and notifications |
| `internal/app` | One application, configuration, admission, start/quit and service assembly |
| `internal/backend/api` | Product DTOs and explicit capability ports; private host tool connections |
| `internal/backend/{codex,caelis,acp}` | Native protocol projection, execution bindings, policy, receipts and recovery |
| `internal/bot`, `tasks`, `eventplan`, `eventcallback` | Identity, delegation, follow-ups, clock schedules and legacy callback recovery |
| `internal/notebook`, `botskills` | Editable Markdown and application-scoped skill installation |
| `internal/machines`, `taskterminal` | Peer routing and owned external task-observation lifecycles |
| `internal/textchannel`, `telegram`, `weixin` | Shared interaction controls and independent authenticated channel ledgers |
| `internal/plugins` | Reviewed portable packages, credentials and generation-fenced Runtime selection |
| `internal/websurface`, `managedupdate` | Browser boundary and managed headless update boundary |
| `frontend/src` | Presentation, temporary interaction, character poses and graphics resources |

`internal/desktop/assembly.go` assembles `app.Application` without Wails/cgo; `app.Host`
injects OS effects. Desktop code does not import concrete adapters. Native services own
processes, bytes, files and OS decisions; renderers receive opaque handles and typed facts.
Supported, available, enabled and OS permission remain distinct. Unsupported operations
fail before changing preferences. `GOWORK=off` excludes sibling private source trees.

Both native hosts register only the backend and desktop `Renderer` receivers
with Wails. Exporting a Go service method does not grant the UI access to it.
For a new UI operation, extend the owning `rendererMethods` interface (or the
platform-specific extension), then run `go run ./cmd/contract-gen` to refresh
the TypeScript method names. Web upload, receipt and restart handlers keep
their own authorization checks and do not extend the native bindings.

macOS owns AppKit/Wails surfaces and shared service attachment. Windows uses WebView2,
current-user Named Pipe/SID checks, private ACL credential files and owned Job Objects.
Its FileStore is not Windows Credential Manager. Cross-builds and CI do not establish
native GUI, permissions, minimum-OS or distribution acceptance. Linux is headless only.

## Runtime projection and authority

The [API contract](../internal/backend/api/contract.go) and adapters retain exact native
Session/Thread/Turn/run/item/request targets, missing/null/explicit-empty distinctions,
approval scope and option IDs. Native identifiers stay internal; product handles route
to the original owner. Optional capabilities require typed discovery/native negotiation.
A message, card, accepted dispatch or animation never establishes execution success.

Codex and Caelis readers own their [snapshot copies](../internal/backend/api/snapshot_clone.go).
The host keeps private routing, attachment and decision metadata in memory.
Only serialization to a UI applies the public JSON contract. Recent reads
select the current input boundary before copying. The composer drops history,
private routing and approval details before copying. `InspectInput` borrows
the published snapshot for the duration of a synchronous read only.

Persist mutation intent, request identity and digest before dispatch. Accepted, rejected
and unknown are distinct outcomes. Unknown effects reconcile their original receipt;
they cannot be replayed with a new ID, moved to another Runtime or retried as new work.
Late replies are fenced by connection/binding generation. Terminal native events outrank
late responses; replayed/history items deduplicate facts without redispatching effects.
Historical callback receipts retain their original catalog, configuration, tools version
and invocation identity.

Initialize required identity and receipt fields only when creating new state.
Existing ledgers decode into empty values and validate their original schema
before any migration or publication. An incomplete ledger cannot authorize
dispatch. A quarantined task keeps its original record and still reserves
the identifiers that can be read from it. Healthy tasks remain addressable.
An adopted task may have no input history. Older inputs can predate native
operation tracking. When a start or send operation exists, its identity
must match the task and its input index. Stops have a separate identity.
A missing input index entry cannot authorize replay of a surviving receipt.

For a connected Caelis Host the resident and each Worker serialize their own
native operations. Rebinding takes exclusive access. A foreground message
can interrupt passive observation reads and return unused retry reservations.
An interrupted read cannot revoke another Worker's evidence. A journal writer
may retry a transient failure once when replacement was prevented. If the
system call is in flight, only its own completion can confirm publication.
If admission ends before dispatch and replacement can still succeed, the
owner reconciles the result against the current draft, reply destination
or Caelis journal. A late intent cannot authorize a new POST.

Caelis checkpoints one private binding by atomic replacement. It reuses
encoded pages after checking detached copies. Pages hold up to 256 items.
Compressed pages also close after roughly 1 MiB of text, keeping each
individual item intact. An append or edit rebuilds only affected pages.
Pages with local image openers are never reused. The adapter checks input
scopes separately from seen identities so a new output event can preserve
the original input attribution.
The adapter seals simple settled receipts in batches of 256 or more.
Each save checks them against the live operation journal. Editing or
deleting a sealed receipt invalidates the group. Pending operations and
mutable records, including approval and Worker evidence, always come
from current state.

Foreground dispatch can show the sending status over the published chat
after checking the recipient and admission state. A feed publication can
reuse the correlated transcript immediately after a successful checkpoint
when the item pages, input scopes, operation journal, owner, attachment
captions and input prefixes still match. It always recomputes the live run,
approval and scheduling state. Uncheckpointed text uses the current view.

Outbox placement and reply routing inspect the published chat without
holding the adapter lock. If a text update is waiting for the next refresh,
the reader includes it when the adapter is free. The composer reads only
interaction state and pending approval statuses. Native submission still
checks the current binding, run and approvals.

The Caelis adapter opens existing V2 files without rewriting them, including
files beyond the old reader's 64 MiB limit. Once the plain checkpoint exceeds
4 MiB, the next normal save packs it as V3 in the same atomic replacement.
The adapter keeps using V3 even when compression takes it below the threshold.
No separate migration or replay is needed. Each packed view starts with
delivery identities, followed by input scopes and ordered item pages.
After the initial save the adapter seals new identities in groups of at
least 512. A new event only updates the unfinished group. The reader
verifies page boundaries, the ordered digest and disjoint identity sets.
It restores compressed receipt batches alongside the live operations,
checking for missing or overlapping entries before exposing the binding.
Both paths enforce a 128 MiB file limit and a 256 MiB limit on the file plus
expanded pages. A failed encode leaves the previous checkpoint intact.
Older builds cannot read V3.

Codex uses the user's installation and standard `initialize` → `initialized` handshake,
then the consumed native methods and field semantics. CLI versions are not an allowlist;
the embedded [schema manifest](../internal/backend/codex/schema/manifest.json) is the
reproducible tested baseline. The handshake does not negotiate an invented numeric
protocol range or establish every experimental capability. Unknown server requests are
rejected; compatibility never relaxes approval policy or discards original bindings.

Caelis uses public service discovery/control and capability negotiation, not private
imports. The app's pinned bundled CLI takes precedence over PATH unless explicitly
overridden; Bot does not overwrite a global CLI or create a second Store, credential or
model authority. Required native Guardian/Agent Team capabilities gate execution.
Bot and TUI share the Host principal; Bot configures only its explicit resident profile.
Native Team settings select reviewer models; existing work keeps its execution snapshot.

Caelis-managed ACP models appear in the Bot conversation picker when the Host
supports Session MCP declarations on external ACP. Native and ACP selections
apply to the same public Session profile and use Core's model, effort and
approval owners. The Agent receives `caelis_bot` as a standard MCP declaration
scoped to the Notebook. The resident excludes Thread tools on both drivers.
Workers retain their own Session, workspace, model selection and tool assembly.
Bot-owned skill files live in the Notebook's standard project skill directory,
where both Core and the external Agent can discover them. Resident profiles carry
execution and discovery settings. The Agent manages its own project
configuration and native tools.

The Connections home reads the saved Bot and Worker choices. Opening or
browsing a model picker queries its visible source. Model, effort and speed
remain a draft until confirmation. One durable preference record stores the
Worker source and its choices. Existing follow preferences continue resolving
to the resident model.

Each environment owns its catalog. On launch with a saved Runtime, Bot warms
each source and quota independently once. Settings and Bot share the same
per-source flights. The native catalogs stay in memory, fenced by settings,
credential/config metadata and the Codex management account epoch. Only sanitized
ACP catalogs persist in SQLite. Login challenges remain scoped to their owner.
A ten-minute observation expires on demand. Readers can display the last
successful observation during a refresh or transient failure. A signed-out
source loses its previous catalog. Failures back off for 30 seconds and explicit
refresh targets one source. Model listing waits up to 750 ms in parallel for
cold observations and reports unfinished sources as `catalog_pending`. Settings
can join a running refresh once for its result. No timer starts discovery.

Settings and `models list` share a source-level summary. Only reported
5-hour and weekly windows appear, with remaining percentages and optional
reset times. Antigravity reads only the Gemini Models shared pool from
structured `agy usage --json` output. Codex uses the catalog's ChatGPT
management connection and the Codex bucket of `account/rateLimits/read`.
Optional decimal or unlimited credits are separate from percentages.
Peer results pass through the same filter before Bot delivery.

Reads coalesce in memory by source and account environment. Entries expire
at the first reset or after two minutes. Empty and failed reads back off
for 30 seconds. Settings reads each source independently. A catalog query
allows 100 ms for an optional result while the bounded read can finish for
the next caller. A changed profile or identity and superseded requests cannot
publish late results. No quota changes a preference or authorizes routing.

A new Worker starts from the saved or explicit selector. Its actual execution
session confirms the requested model and parameters before sending the prompt.

Current profiles use Core's ordinary shell and environment defaults. When
selecting ACP on an earlier profile that explicitly encoded those defaults,
Bot uses the existing idle renewal and keeps prior history and receipts under
their original owner. A custom execution binding remains in use and selection
returns a compatibility error. Older Hosts continue to support their existing
native and Worker choices.

Antigravity launches the official `agy acp` over stdio. The adapter uses the
published Go SDK v1.13.0 to offer draft wire v2 (`schema-v2.0.0-beta.8`) and
accept stable wire v1 (`schema-v1.39.0`). Each protocol uses its typed
session, configuration, prompt, cancellation and reverse-request payloads.
V1 resolves the turn from its prompt response. V2 records the insertion
receipt and waits for the matching user message and terminal foreground state.
A transport loss preserves original request and outcome evidence.
The resident retains its fresh-session activity shortcut. Worker
[v1 updates](https://github.com/agentclientprotocol/agent-client-protocol/blob/0514d64fa228df0b9def0446829d49046fc2e0f4/docs/protocol/v1/prompt-turn.mdx)
identify a Session. Even on a fresh Session the Worker's prompt RPC can stay
open throughout execution. Output, including a tool call, never acknowledges
an individual input. Losing the connection without confirmation keeps its
outcome unknown. A stopped prompt can also have unknown delivery.

A live input and a confirmed one both render as ordinary messages. Keep
the original request for reconciliation, present refusals with guidance and
offer a single check for an uncertain input. The workbench can accept a new
draft or stop the current execution while a prompt RPC remains open.
A new edit stays independent of the submitted one. A v1 rejection or loss
discards unconfirmed provisional activity while retaining output of other
confirmed inputs in the same turn.

The Worker list joins the latest host observation to committed history by
task and execution without reopening the owner or saving the transient wait.
For live requests outside Guardian scope, the delegating resident receives the
native request through Interactions. The workbench sees the pending state.
Stop admission fences further choices and pending notices for that execution
before the cancellation write completes.

[V2 prompts](https://github.com/agentclientprotocol/agent-client-protocol/blob/0514d64fa228df0b9def0446829d49046fc2e0f4/docs/protocol/v2/prompt-lifecycle.mdx)
target the negotiated Session in every foreground state. An unknown state
does not establish idle or a stop target. Recovery still requires the original
owner and resume snapshot. Each prompt uses its original request ID as its
native idempotency key. Its response settles insertion and its matching message
places it in the timeline, in either arrival order. Foreground state drives
task status, stop targets and completion independently. A held or refused
prompt leaves existing work and native decisions intact.

A successful `session/cancel` write requests a stop. The original foreground's
`idle(cancelled)` acknowledges cancellation. Covered, uninserted prompts
receive `-32800`. A newer prompt can follow a successful cancellation write
before idle. Keep the fence on uncertain writes and turn-bound steering.

ACP v1 does not standardize a mid-turn steering capability. For any v1 Worker
connection (unless the peer explicitly sets `midTurnSteering` or `steering` to
`false` in `agentCapabilities.meta.antigravity`), no version or harness-name
allowlist gates admission. Once the tail prompt's full JSON-RPC frame has been
written cleanly (even before the first assistant output), an authorized
follow-up can send another `session/prompt` on the same connection, Session and
execution, and the peer's actual response decides. [AGY documents overlapping prompts](https://antigravity.google/docs/changelog.md),
and [wire observations](https://discuss.ai.google.dev/t/210161) explain the
missing read boundary. Other v1 servers may queue the prompt behind the active
one. The resident stays single-prompt on v1.

ACP v1 separates running dispatch state from final turn outcome. For a v1
Worker's initial start, idle continuation, and mid-turn steer, once
`PreparedRequest.Dispatch` completes cleanly, the adapter transitions that live
request (and matching task/user row projections) to non-terminal `sent` without
waiting for `end_turn` or promising the model read the prompt. `delegate`,
`tasks read` (`requestId` and `view: "status"`), and the workbench immediately
surface `sent` / running without warning flashes, while `verified` results
still require completed final output. `sent` is never settled onto the disk
ledger (`settledRequestOutcome` stays `accepted`, `rejected`, `conflicted`);
restart, disconnect, cancellation, ambiguous RPC errors, or checkpoint save
failures demote `sent` back to `unknown` without replay. ACP v2 retains its
native `MessageId` insertion receipt model unchanged.

Stop and pending decisions block admission. An earlier `end_turn` (whether an
immediate handoff or completion before a queued follow-up starts) can precede
trailing chunks or later steered work. Keep the execution open until all RPCs
settle, retain native message IDs where available, and treat unkeyed segments as
display order only. Only clean completion across all non-rejected RPCs confirms
the steered prompts. Acceptance does not establish when or whether the model
read an input, and queueing never counts as read. Explicit pre-admission
refusals (`-32601`, `-32602`, `-32000`, and Antigravity's waiting-for-decision
`-32603`) reject only that request without disturbing the active turn.
Cancellation, transport loss or ambiguous errors leave unconfirmed inputs
unknown and reconcile by original request without replay.

A proven refusal before Worker dispatch returns its phase and cause. If the
original submission has crossed the dispatch boundary, retain its task and
request IDs and read the original receipt. The Manager returns the live input
receipt after dispatch. It reconciles the original request on observations
and explicit reads. Bounded reconnect attempts reopen the original Worker session
without sending the prompt again. A v2 resume snapshot can restore foreground
activity. An unanswered prompt without exact insertion evidence remains
unknown even when its session resumes.

The resident starts in the Notebook with Bot's scoped stdio MCP and native
workspace discovery for `Notebook/AGENTS.md`, `caelis-bot-core`, `caelis-visualization`, and projected
plugin Skill links in `Notebook/.agents/skills`. Non-native ACP peers without
workspace discovery fall back to host-provided rules and selected Skill paths.
Worker Sessions use their own workspace and the Agent's native configuration
without fixed host worker instructions or prompt prefixes. Agent login belongs
to the CLI. Bot-owned MCP and Skill selection is captured on the next session
open, and managed Skill links under `Notebook/.agents/skills` update
immediately on plugin toggles. ACP session options provide model and reasoning
choices. Worker catalog discovery uses an independent session, and selection
requires native readback before input is sent.

The Notebook resident gets its own official agy child on first open and when
loading the original Session after a disconnect. ACP exposes no per-Session MCP
rule selector. The resident child launches with agy's documented `--sandbox`
and `--dangerously-skip-permissions` flags. The latter covers all tools in that
child, including commands, file changes and other MCP servers. The adapter
supplies no permission replies and writes no agy settings. Workers, catalog
probes and other ACP agents omit those flags and retain their agent's review
behavior. A delayed permission or missing prompt response never causes a
relaunch or a prompt replay.

V1 uses `loadSession` when advertised. V2 requests `session/resume` without
history replay. Bot retains the local conversation and preserves the original
identity and receipts. When a resident session cannot be reopened definitively,
its messages are kept under the old owner and a fresh context receives new
inputs. The original Worker binding stays available for history and receipts.
Bot keeps up to two idle Worker processes warm, preferring sessions that cannot
reload. Under pressure it releases older idle processes. Continuation reopens
only the original native session and requires its original workspace.
Legacy Dream and Handoff summary rotation is retired: Bot does not inject or
consume old handoff summaries, ignores historical Dream/Handoff files without
deleting user disk data, and rotates directly through idle conversation renewal.

Clock and legacy callback wakes use Bot's existing delivery ledger. Registration
references remain provenance. ACP admits wakes while idle and checks
deadlines and duplicates at the original receipt boundary. Prompt modality
capabilities select inline images, audio or embedded data. Assistant and tool
attachments come from typed payload bytes and use the existing chat media,
history and Worker file handles. Markdown and resource URIs carry display data.

Use `models` with `environments` for connected targets or `list` for the
selected environment's delegatable profiles and model-specific effort values.
Worker profiles name one runtime and model. The catalog returns a Bot profile
handle that carries the exact native selector so the target can validate it
without discovery. The native Caelis selector is passed through unchanged,
including ACP profile IDs. Existing saved settings and receipts retain their
original model. A historical hash-only handle can still match a saved model.
For a fresh choice, the current catalog supplies an executable handle.
Explicit peer overrides use their own preparation and start operations. The
target saves the selection with the original binding before it accepts start.
Peers without those operations reject the override before execution.

[Bot](../internal/bot/idle_conversation.go) applies one daily policy to Codex,
Caelis (including Core-managed ACP) and direct ACP. The local day starts at
04:00. Renewal requires four hours without human interaction and no ordinary
conversation since that boundary. Approvals and answers refresh the human
clock across providers. Automated notices and timers do not. Startup, clock,
readiness transitions, wake and the first ordinary prompt share one attempt
per logical day. Persist the day before dispatch. Pending turns, approvals,
answers and bound replies take priority. A pending Caelis approval or operation
can stay with an independently bound Worker through renewal. Unattributed
requests still block adoption. Adapters retain native readiness, receipt
reconciliation and atomic adoption of the observed session and turn.

The [SQLite IM](../internal/chatlog/conversation_activity.go) supplies the last
ordinary user input across providers and the first admitted user input for
the current durable ChatOwner. Check before admitting the triggering request.
An ingress receipt alone has no weight. A retry from the same channel and
pairing keeps its original receipt and owner across renewal and restart.
It neither dispatches again nor advances the human clock. Empty or
unattributed sessions stay put. After 72 hours without human interaction,
renew without reading density. A session aged at least 30 × 24 hours also
qualifies. From 6 × 24 hours until then, compare the last 72 hours with the
entire interval from first input up to that window.
Renew if the recent daily rate is at most one quarter of the earlier rate.
Use elapsed durations including quiet and fractional days. A message exactly
at the cutoff is recent. Missing earlier samples cannot establish a decline.

Count distinct admitted user messages (including steer) and the last completed
reply to each human turn. Exclude progress, tools, controls, automated turns,
Worker internals and replay duplicates. Caelis confirms a final answer only
when the turn succeeds with an eligible trailing text segment. A closed
bubble alone can also be progress. On reconnect and older pages Core can
omit transient lifecycle events. Retain confirmed replies by durable owner,
turn and message ID. Unmarked trailing text and legacy bubbles cannot
increase the earlier rate. Allow at most one possible recent reply per
human turn with no confirmed answer when testing for a decline. The existing
IM keys and timestamps survive restart and paging. Runtime completion
counts and native history scans are unnecessary.
Unavailable evidence defers renewal without blocking input.

A committed binding routes future input. A failed switch leaves the source
available and an uncertain creation keeps its original native receipt.
Only proven loss of the original resident permits independent reconstruction.
Normal renewal does no inference, summarization or additional prompt injection.
The managed Notebook rules explain local time and on-demand history lookup.

Codex defaults to `on-request`, `auto_review` and `workspace-write`; Caelis uses native
Guardian auto-review and its workspace boundary. Only explicitly listed built-in Bot
tools receive direct approval policy in [botpolicy](../internal/botpolicy/policy.go).
Worker creation/continuation and persistent schedule mutations remain reviewed.
Native deferred tool discovery, external MCP services and ordinary sessions retain their
policies. Tool annotations, prose and character state are never permission grants.
Review failure, rejection or timeout cannot turn into a manual Allow bypass.

The Caelis adapter requires `session-assembly-v1` and
`session-profile-tool-sets-v1` before any Session mutation. The desktop
resident selects `fs`, `web`, `shell` and, when available, `computer_use`.
It omits `planning` and `collaboration`. The native Worker uses ordinary
Session creation, its own workspace and model, and Core's default tool sets.
Both use the same Core assembly. Only the resident receives the private
server and its operation grants. New Sessions carry no callback catalog.
Historical Worker preparations may recover original receipts. They cannot
create a replacement Session or grant on restart.

The resident advertises one private stdio MCP server, `caelis_bot`. Its enabled
catalog is a subset of `delegate`, `tasks`, `models`, `interactions`, `schedule`
and `schedule_update`. Caelis resolves names such as `caelis_bot__tasks`.
Codex uses the `mcp__caelis_bot` namespace. ACP uses the Agent's discovery
format. Codex projects direct grants for `tasks`, `interactions` and
`schedule`. Its model directory stays under review. ACP keeps its own policy.

### Codex resident reconnect

The shared Codex daemon can keep a stdio child or start a new one from a
retained thread configuration. Bot publishes a restricted connection file
under `.codex-mcp/` beside `bot.json`, outside the Notebook. Its path is
stable for the same state path and Bot identity. The resident launch receives
`CAELIS_BOT_CONNECTION_FILE` alongside the v2 service and catalog, without a
bearer or socket address. Each bridge atomically replaces the file. A random
local endpoint avoids address reuse and a fresh bearer rejects older grants.
The private file belongs to the local user and does not isolate processes
running with that user's full file access.

Each call reads one snapshot and keeps the original Codex call ID and native
turn attribution. An unavailable or invalid binding fails that call. No call
is redirected to another bridge after dispatch. Reconnection does not refresh
a cached catalog or change tool approvals. A child or thread configuration
from 0.38.2 with only the old endpoint and token cannot discover this path.
Recovery requires a fresh resident launch configuration and a child running
the updated binary. A successful MCP configuration reload alone does not
establish either condition.

### Caelis resident source consent

The [Core v0.97.0 contract](https://github.com/caelis-labs/caelis/blob/b2ce42978f20d759e34b64fe727f213cbf2681d7/docs/session-profiles.md#pinned-mcp-source-consent)
requires `session-mcp-source-consent-v1` and a native auto-review resident.
Older hosts, manual profiles, Workers and
external ACP drivers receive no new grants. Switching the resident to ACP
removes Bot's native rules in the model change itself.

For a new idle prompt, verify the current executable, Notebook, restricted
bridge connection and complete enabled catalog against the explicit stdio
service. The private child reports only a digest of its effective launch.
Bot computes each expected fingerprint locally and requires the exact ready,
fresh directory at the current Session and configuration revision. A cold
launch or mismatch leaves review in place. The next idle submission can check
again. Status queries never start a child or wake a model.

Only these literal `request.type` values may satisfy Core's source check.

| Tool | Operations |
| --- | --- |
| `tasks` | `list`, `read`, `stop` |
| `models` | `list`, `environments` |
| `interactions` | `list`, `read` |
| `schedule` | `context`, `list`, `read`, `inbox` |

`delegate`, `schedule_update`, SSH host discovery and all decision or answer
variants retain normal review. Every independent policy and ownership check
still applies. Stop binds the original invocation to an owned active execution.
Routes that cannot carry its exact execution key must reject the request.

Bot writes the complete server selection with a revision precondition and
one journaled operation ID. It verifies the committed configuration by reading
it back and reconciles missing responses through the original receipt. No rule
is copied from a historical name or transferred to another Session.

### Resident bridge lifecycle

Codex starts and resumes with a fresh bearer for this catalog and disables
both historical split services. The host rejects legacy tool names and
protocols. It never translates a prior approval or retries an old invocation.
Earlier history, request IDs and uncertain receipts remain readable.

Caelis replaces its old `caelis_tasks` declaration in the existing Session
configuration. Only a private stdio launch in the same Notebook can migrate.
A conflicting server blocks the update. The new connection file and bridge
version isolate retained children of the previous release. Direct ACP binds
its declaration to the current resident connection. The server uses the
Bot-owned Notebook as its working directory. A restricted connection file gives the process its local endpoint
and tool catalog. Notebook MCP calls use their stdio request identity for
submission recovery and carry no native Session, Turn, or input channel identity.
Core owns discovery, manual approvals and Guardian auto-review. Worker Sessions
keep their native configuration and tools.

With `session-profile-tool-sets-v1`, Bot selects `fs`, `web` and `shell` on
a new workspace-write Caelis resident with private MCP. A Host advertising
`session-profile-computer-use-v1` also receives `computer_use`, selecting Core's
paired Desktop World Skill and tools. Reattachment and model changes preserve
the Host's current capability choices. A plugin edit keeps the existing
tool sets. Hosts without the tool-set selector keep their defaults. Workers
keep their own tool selection. The generated protocol and packaged binary stay pinned
together to the formal Core release.

On upgrade, Bot asks Core to cancel an active resident turn before clearing a
non-empty legacy application tool catalog on the same Session. Bot preserves the
journal and Worker bindings without claiming or replaying callbacks. Starting
with Core v0.86, callback receipts remain readable by original ID. Core settles
pending receipts as cancelled and claimed receipts as unknown at Host startup.
Explicit Session creation still supplies the empty-catalog version token for
compatibility with older Hosts. Native MCP configuration updates omit the
callback fields for an empty catalog.
Existing background grants can still be revoked or used to complete their
original schedules. New arrangements wake the resident as external material.
Worker native approval requests are delivered to the resident Bot first. The Bot
reads the Runtime projection, including original details and offered options,
and submits only an offered native option. Missing context or high-risk choices
are discussed with the user in ordinary conversation. Runtime owns credential
masking and protocol-level redaction.
The conversation decision route requires a single pending user request
across the active and retained owners. A missing observation during recovery
cannot grant access to a Worker decision. An explicit refusal before dispatch
releases the channel claim in the same checkpoint as the input receipt.
An uncertain dispatch keeps its claim until the original owner settles it.

No resident offers a model tool for replacing its Session. Memory review stays
in the current Session and is
independent of native compaction.

Caelis resident and native Worker prompts keep supported images as typed
visual input. Other attachments use private copies in separate resident and
Worker directories. The native reader gets an absolute path scoped by Session,
request and attachment position. Chat keeps the user's caption. A repeated
submission checks the original receipt before touching files. Explicit cleanup
can retire resident copies older than 30 days while the resident is idle.
Worker results use Markdown links to files inside the assigned workspace.
The adapter verifies the completed assistant message and the file's current
location before serving bounded bytes by opaque handle. Historical resource
links still verify ownership, size and digest before private atomic download.

Worker notices and interaction tools belong to the resident that delegated
the task. The host rechecks the live request after admission, journals one
notice per original approval or asynchronous question generation and keeps
sibling field handles together. Switching the selected resident transfers no
authority. A lost receipt requires reconciliation before any new action.

Codex native questions and MCP forms and session-bound ACP forms travel as
synchronous approvals. Asynchronous Worker fields use the original call,
generation and per-field reply claim. Caelis automatic review stays native.
The Bot reads the Runtime projection, including its original fields and
choices. The native adapter owns protocol redaction. An unsupported bound
ACP form can only be declined. An unbound request cannot be attached to
another task.

Only an Antigravity v1 tagged run_command with matching args and rawInput
can omit BypassSandbox. Its unknown value is distinct from false. A supported
v2 command subject likewise makes no claim about sandboxing. The Bot reads
structured fields without the original transport envelope.

Only the delegating Bot can submit a Worker decision. It asks the user for
missing context or high-risk authorization in ordinary conversation. Desktop,
Web and messaging channels retain the resident's own approvals. The backend
also rejects direct user decisions targeting a Worker, including retained
remote handles. Workbench observations carry only the approval handle, status
and availability of the original website action. History cannot authorize a
decision. A lost response is reconciled against the original request.

The `answer` branch accepts `present:true` with the original asynchronous
question ID. This displays the existing question and keeps it pending. A later
answer uses the original binding and the same claim as the user-facing channels.
The `decide` branch accepts only choices offered by the original Runtime.

## Independent lifecycle and recovery

Windows, pet visibility, chat, settings, task observation, Worker execution and Runtime
attachment have independent lifetimes. Closing or hiding a surface cannot stop work.
Codex reaps only an owned process and exact owned work; PID fallback also checks birth
identity, never a global process-name kill. Bot detaches from the shared Caelis Host
without stopping it or cancelling shared native Workers.

An explicit conversation choice checks the destination and commits the route
before reporting success. Desktop and channel ingress then share the selected
resident. Each provider's existing Session, observer, tool bridge and native
receipts continue through a switch. Results enter the shared IM and approvals
and answers retain their original targets. Both Sessions use the same Bot
identity, task manager and Notebook. Startup reads the effective preferences.
Legacy pending model selection records remain inert.
Only first activation transfers unsent attachments to an empty target.

The application owns a single task manager. Startup and bounded recovery
publish it through the same path, including report delivery and tool bindings
for every retained resident. Artifact reads follow the invoking conversation.
Plugin listings and details are scoped to the original engine and generation.
Background connection recovery rechecks the binding before publication and
stops at restart admission or shutdown.

Worker preferences are saved independently. New tasks bind the selected model
and execution owner before dispatch. Existing tasks, continuations and receipts
keep the original owner and execution settings. An unavailable explicit model
refuses new work on that route. Following the conversation is a separate choice.

Codex settings connect to the public App Server for the local Codex home. Account
reads, device and API-key login, logout and model discovery use one settings
connection. Local Codex Worker profiles use that same account and complete model
list. The daemon owns sign-in attempts across client disconnects. Bot cancels an
identified attempt by its native login ID and reports an unconfirmed outcome
when that ID was lost. Peer Workers report capabilities from their own execution
host.

Recovery reconnects the original owner first. Automatic Caelis recovery starts a service
only after public status confirms `stopped` for the saved Store/principal. Bundled CLI
preparation and explicit activation also use public `service start`; Core owns compatible
Host reuse, busy/idle replacement and non-downgrade. Bot never kills a shared Host.
Manual and automatic Codex reconnect probe the saved shared endpoint. If the daemon
is unavailable, both use the public `app-server daemon start` for its original home.
Codex owns PID records and startup arbitration. Bot coalesces starts per home,
checks the handshake again, then reconciles the original receipts.
For a resident with a saved shared Codex endpoint, its adapter owns transient
connection retries, including cold start. Five quick probes give way to
30-second through five-minute waits; each command and handshake has a deadline.
System wake, a newly due reminder and manual reconnect can advance a long wait.
Authentication, protocol incompatibility, trust decisions and uncertain effects
retain their existing action or receipt checks. Private owners and retained
Workers keep their own bounded recovery. When admitting a fresh local task on a
reopened Codex Worker-only binding, a verified missing private socket or exited
private process allows connection to the standard local daemon. Bot first
archives the original endpoint, process identity, task bindings and receipts.
A private process may still be running after its socket disappears. Recovery
leaves that process alone and retains all uncertain effects. Archived history
authorizes observation only. A switched-away or saved resident conversation
keeps its native owner and reconnects through its original endpoint.

A Caelis Worker binds the committed native Session before it reads the selected
model, effort and speed through the Session's presentation resource. Readback
failure leaves the start pending with its original binding. Once the first
prompt is journaled, the original receipt governs recovery even if execution
settings become unreadable later.

Observers and reads recover with bounded attempts/deadlines; one failed Worker/channel
cannot gate resident connection or controls. Wire projection drains oversized values;
bounded queues and observer restart preserve receipts. Reconnection does not prove that
work survived. Activity evidence is separate from receipts. An idle
Worker may still have an unresolved input outcome. Completed/not-loaded is not a permanent Worker ban.

Draft restoration never sends. Exact receipts reconcile optimistic messages; rejection/
uncertainty retains content without overwriting newer edits. An in-flight draft save can
cross the automatic clear for its named accepted submission when no user edit has
advanced that revision.

Before a queued Caelis input becomes visible, the host binds its file IDs to
the submitted bytes. A later pick of the same path gets a new ID. Rejection
keeps the original selection separate from newer edits, including after reload.
Restore adds the retained version to the editor. Picking again selects the
current file. Neither action sends a message. A pending receipt keeps its
selection reserved, and acceptance consumes only the matching IDs.

Screen submissions have independent receipts. Stop records its exact target before dispatch and cannot affect a
newer execution. Cancellation after dispatch may be unknown, never presumed unexecuted.

Failures degrade only their owning capability. Raw errors, protocol states, retries and
credentials never enter chat, bubbles, OS alerts or settings warnings. Diagnostics are
sanitized, deduplicated and bounded. Exhausted unsafe recovery exposes one calm recovery
surface with privacy-safe feedback and restart, preserving work without restart loops.

## Durable data, IM and skills

Bot identity, Notebook, appearance and product tasks survive Runtime choices. Native
bindings, credentials and execution receipts retain provider scope; switching never
migrates unknown work. Private writes use restricted files and atomic replacement;
corrupt identity/receipt evidence is preserved and cannot authorize a replacement owner.
Diagnostics export allowlisted states/counts/versions, not prose, paths, arguments or IDs.

[Notebook](../internal/notebook/vault.go) is the resident writable workspace, not HOME.
`MEMORY.md` and dated Markdown notes own long-term memory; generated `INDEX.md` indexes
paths/titles and ignores hidden directories/symlinks. Native reads or `rg` search bodies.
Only the index is rebuilt; edits/deletions persist, with no automatic Git/cloud sync.
Legacy private Memory data remains stored but `bot_memory` is not executable/discoverable
and is not automatically migrated or claimed as Notebook search coverage. Workers have
independent directories/instructions; these scopes do not isolate processes of the same
OS user or full-access execution.

The Notebook index skips `artifacts/`, `cards/` and `ChatHistory/`. An explicit
`tasks` file read with `notebook: true` stages a new, standalone Worker result
inside a fresh `artifacts/YYYY/MM/DD/` or `cards/YYYY/MM/DD/` subdirectory.
A private receipt outside the Notebook binds its original invocation, Worker
file reference, physical file, size, modification time and SHA-256. Plain
file writes, earlier files and failed reservations never acquire this status.
Codex and Caelis link staged files to private verified copies. Cards retain
their existing per-message source snapshots. Other links keep their normal
path semantics.

After connection and on hourly ticks the app attempts one idle pass per
local date. Keep the creation and delivery dates, today and at least 30 full
intervening calendar days. Only a committed completed assistant link with
a resolvable independent copy permits retirement. Unsettled work, original
path references, changed identity or contents, links, extra files (including
`.keep` and `.in-use`) and uncertain evidence prevent removal. Before unlinking, scan
regular files in the visible Notebook tree regardless of extension, except
generated history and navigation. Match the unique delivery directory ID
in absolute and relative paths, including percent escapes. Reuse one 64 KiB
buffer with overlapping reads through each file’s initial size. A read error
or detected change defers retirement for the pass. The app consumes
the private claim before unlinking just that file. An interruption may leave
a copy behind. The private chat bytes and receipt remain for history and
replay. Task scratch cleanup follows the Resources manual under the creating
agent's ownership. The app never sweeps the system temporary directory.

Private SQLite IM stores visible user/assistant messages, control receipts and completed
Artifact-bearing tool labels with stable request/item IDs. Channel ingress can precede Runtime submission. The original native receipt and
streaming updates patch the same item. A transport receipt alone does not count
as a prior submission when testing idle renewal. Chat pages local IM even offline;
Runtime owns execution/tool history. Reconnect reads a recent Turn, not full history.
Optional display sync/Worker reads cannot block admission. Damaged display databases are
preserved before rebuilding; disk failure retains live cache. Artifacts are host-resolved
handles, and preview/open/save revalidate the file. Caelis and Codex resolve
explicit assistant Markdown file links inside Notebook. Codex also accepts
already-bound temporary results. A standalone `.a2ui` link retains a bounded
UTF-8 snapshot under its message handle after checking any SHA-256 pin.
History loads reuse private, digest-verified snapshots. Without a snapshot,
only a pinned version may be recovered. The original Markdown and labels
remain in the message. The host retains linked images per message and opens
websites in the platform browser on request. Desktop-only absolute links
outside this scope use the current local file identity and need an exact
pin for interactive cards. Their handles stay out of shared IM, Web routes
and Worker transfers. On desktop, a click on an HTML file uses the verified
local document path and the system HTTPS handler. Web offers an authenticated
download. HTML stays out of the document reader. Chat and Worker cards use
only an explicitly linked, retained image as the page cover. Displaying a
message never executes the document or launches an app.

For a published Caelis resource outside the loaded view, the host checks the
completed tool result in private IM under the original Store, principal and
resident Session. A matching handle still requires the original resource
download and byte checks. A path in message text cannot grant access.

Completed Codex ImageGen items contribute a chat tool result when the native
`savedPath` names a PNG inside the original thread's generated-image directory
under the App Server's handshake home. The adapter discards inline tool payloads.
The host retains the validated bytes and thumbnail in MessageMedia and the IM
stores the item identity and media handle. A read of up to five recent turns
can restore missing tool displays and recover the original Markdown of matching
older IM rows after reconnect. It only patches known replies and does not replay
the native turn.

The resident binding installs the English Personal Agent rules in
`Notebook/AGENTS.md` before connecting or switching runtimes. The app locks
the Notebook while it updates its marked block and publishes the combined file
atomically. Bytes outside the marked block remain user-owned.

Codex, official `agy acp`, and Caelis (via `inherit.cwd_instructions: true` on
its explicit Application profile) discover `Notebook/AGENTS.md` natively from
the Notebook cwd without prepending workspace rules to the first user message.
Caelis sets `inherit.cwd_instructions: true` on new resident sessions as well
as idle renewals and lost/archived rebuilds; existing pre-upgrade sessions keep
their immutable creation-time `inherit` setting until the next renewal or
rebuild. With `inherit.cwd_instructions: true`, pinned Core v0.97.2 assembles
native `<user_custom_instructions>` in precedence order (Host process
`SystemPrompt` if set, `Notebook/AGENTS.md` in the bound cwd without parent
traversal, and global `~/.agents/AGENTS.md` overridden by `Notebook/AGENTS.md`
on conflict), while keeping sandbox, permissions, tool sets, MCP servers, Skill
roots/dirs, and `inherit.workspace_memory` isolated in the explicit profile.
Core-managed Antigravity uses native discovery from the Notebook cwd. Only
direct ACP peers without native workspace discovery retain the host fallback
(`ReadWorkspaceRules`, `SkillInstructions`, and selected Skill paths), keeping
receipt tracking across restarts without repeating uncertain inputs. Runtime
caches and an earlier session's history can limit when an edited rule becomes
effective.

[Packaged English skills](../internal/botskills/skills.go) are installed for the
resident in `Notebook/.agents/skills`. Selected plugin Skill links are
projected into `Notebook/.agents/skills` via a shared workspace manager
(`.caelis-bot-links.json`) across Codex, official `agy acp`, and Caelis so
standalone AGY usage, plugin toggles, and backend switches stay aligned while
protecting user-created directories, files, and links. The app retains its
private bundled copy for host workflows. Discovery exposes metadata and the
model reads the manual and its references on demand. Worker scopes receive
their own native rules and skills with no fixed host worker instructions or
prompt prefixes. New Worker input cannot use the private Notebook as its
workspace, including a nested directory. Original approval, question, and
receipt access stays with the existing owner.

Resident project Skills live under `Notebook/.agents/skills`. Codex discovers
this directory natively. The Bot adapter registers it as a Skill directory for
Caelis's explicit Application Session. The `bot-core` script uses Python 3.11 or
newer to validate and write standalone MCP entries directly to
`Notebook/.codex/config.toml` for Codex or `Notebook/.mcp.json` for Caelis.
Bot defaults the application-owned Notebook to trusted through each Runtime's
native configuration when its trust is undecided. An explicit untrusted choice
is preserved. Before writing trust, the Codex adapter durably records the
pending change. Only a definitive rejection or a read confirming the exact
trusted and enabled Notebook can clear an uncertain write. Inherited trust
cannot confirm that write. Native approvals still apply to discovered tools. Codex applies
changes at the app's existing reconciliation boundary through native reload.
The native writer and bundled script save the Codex projection under the same
workspace lock. A private-mode copy in `.codex/.caelis-bot-upgrade.toml`
preserves their last published settings across v0.22.4, which regenerates
the entire project file. On re-upgrade the Bot restores the native entries
and regenerates plugin entries from the current catalog selection. Caelis
watches user-configured MCP from the trusted project directly. The built-in task
service is selected on the resident profile. Workers in their own workspaces
retain their native defaults.

Each resident Session begins with the current `MEMORY.md`. Bot reads Notebook
paths on demand. `chat.sqlite` owns the IM transcript and accepted user activity.
Native Session provenance stays private in each observed row. The transcript
scopes local IDs by Session and updates existing bubbles in place. For Caelis,
the Store, principal and Session identify a chat row across Host restarts. The
live Host instance still fences native receipts and input sources. Upgrade
reconciles older copies using native item identities, retains the first
display ID and time, and preserves references through the former display IDs.
A native observation can restore an older row's durable Session provenance. A card or
quote references its displayed row, and the host resolves that row to its
original Session before dispatch. Unavailable or unproven sources receive a
local refusal. The quoted submission's draft and Web receipt follow that
original Session even while a different Runtime remains selected. Ordinary
input keeps the selected ingress route.
The app projects settled user and Bot text into read-only
`Notebook/ChatHistory/YYYY/MM/DD.log` files by local date, with `baseline.log`
for undated history. The archive keeps display order and the original multiline
text. Controls, host activity, task and question cards, and unfinished stream
updates stay out of the archive. SQLite remains the source and queues affected
days in the same transaction as transcript changes. Startup backfills existing
history, repairs missing files and resumes pending work, then a five-minute batch
reads the affected date ranges and atomically replaces files whose contents change.
A changed local calendar triggers a one-time reprojection on restart. Upgrades
rebuild from SQLite and verify all new files before retiring old daily files
that match both the previous inventory and the verified bytes. Unknown files,
including unverified `conversation.jsonl`, stay in place. The Notebook archive
uses real directories. A collision stays queued without replacing user data
or following links. The resident uses native reads under its existing policy.
Worker configuration and prompts omit the archive. Original Worker handles,
reminders and delivery receipts remain in their owner records
across a resident replacement.

Calendar and clock arrangements can be registered from any resident tool turn admitted
by the native policy. The Bot owns the saved arrangement, due time and cancellation.
New Caelis activations enter as native external material with the resident's current
sandbox and permissions. Historical arrangements with Core grants retain their original
grant and revocation checks.

## Workers, peers and files

Only explicit reception opt-in in `WorkerPeers/listener.json` allows inbound
Worker requests. Historical dedicated addresses carry no consent. Desktop
opens a dedicated authenticated service on port 9317 by default when enabled.
The web host gates the same protocol on its configured HTTP listener and
opens no additional port. Disabling reception preserves grants, outbound
connections and original Worker ownership. Revocation is separate.

The Bot decides when to delegate within the user's instructions. A resident
caption, input kind or reminder category does not confer Worker authority.
The bridge still authenticates the invocation. Runtime connectivity, execution
ownership, native approvals and original request receipts remain independent.

Codex Worker creation and continuation share the caller's bounded dispatch
budget, including lock acquisition. Diagnostics correlate native phases using
a request fingerprint. A missing create receipt without a bound thread stays
unknown. After a lost turn reply, Bot can read the bound thread once and
match the original client message ID, even with an active subscription.
Neither case permits replay.

The desktop and Web workbenches join retained messages with the bounded observation
from the original Worker. The adapters project typed tool rows, diff and
command output when available. Timeline reads and native control updates
advance independently. Each differential read sends at most 512 known rows
and applies the returned order to the same task's retained rows.
Tool expansion and reading position are
presentation state. Approvals and answers use the existing interaction owner
and ledger. Explicit follow-ups use the same Task Manager and original request
receipt. A stop is fenced by the observed execution. Web follow-up, receipt
checks and stop require the browser's current editor lease. They use the
Task Manager's receipts directly. Terminal attachment remains native.

Manual workbench pastes share chat clipboard handling and previews. Each
selection belongs to its Worker and runtime, separate from resident drafts.
Only opaque IDs cross the renderer boundary on send. The host resolves them
into the existing Worker file pipeline. Attachment-only inputs use the neutral
`[Attachments]` caption required by the text-based task contract. A refusal
keeps the selection editable. Live Caelis steering is text-only and rejects
the whole batch without starting another Turn.

The workbench binds live Caelis and Codex input to the observed owner and
Turn. Caelis checks the Session, handle and run before posting to `/steer`.
Codex checks its live thread and run before issuing `turn/steer` with
`expectedTurnId`. A changed target cannot start an idle prompt or redirect a
draft. Direct ACP v2 supports concurrent prompts on the negotiated Session. Direct
ACP v1 Workers allow overlapping `session/prompt` after live activity without
version or harness-name pre-checks (unless explicitly opted out), letting the
peer's real response decide while keeping the resident single-prompt. Both
workbench and delegated v1 steering are fenced to the observed execution.
Receipt checks read the original operation. Stop requires an empty editor.

[WorkRuntime](../internal/backend/api/work_service.go) is shared by local adapters and
Bot peers. `tasks.Manager` owns product ordering/visibility, routing and finite reports;
native Runtime owns execution, permissions, messages and task state. Submission IDs derive
from the original tool invocation, so identical prose is not deduplication identity.
Creation-only title/workspace/environment cannot rebind a retained task.

Machine, Runtime, owner and operation persist before execution; unknown results never
select a fallback environment. Observations/history use canonical message IDs; unreadable
history retains cached content, never empty success. Native completion does not close pending questions. Legacy finish receipts
retain their original execution and closure scope. The default task read joins
completed final answers and file publications to full messages by native turn
and history ID. The host rechecks the owner and execution after reading and
binds continuation cursors and delivery coverage to the resulting content.
Missing evidence retains the history path and cannot suppress a notice. Host reports use durable
`SubmitSystem`/`SystemReceipt`; native provenance hides them from IM/channels. Prose
cannot classify human input as a host notice.

Codex Worker read state is independent of report delivery and resident
auto-read. Only successful tool delivery of the complete unread results
authorizes a revision-checked update. The adapter retains up to 64 recent
delivery proofs in memory for ten minutes. If publication lags delivery,
a matching notification or reconnect can trigger a fresh check of the
original Worker and completed turn. A continuation can count earlier
deliveries only when their message IDs and content hashes still match.
When an acknowledged revision starts at an earlier turn, the adapter keeps
the delivered continuation's proof until its original deadline. A fresh
read must identify that same completed turn as the first unread turn
before the adapter can acknowledge its own revision.
Manual unread marks, conflicting revisions and incomplete results stay
untouched. Reconciliation never resumes a thread or submits work.

At each delivery opportunity the task manager groups ready completions for
one resident provider, Worker runtime and machine. It packs whole entries
within the system message budget without delaying a single result. Each
execution keeps its report ID. A batch adds one shared dispatch ID to those
records before submission. The original receipt settles those exact members
even after continuation or restart. Only a proven deferral returns unread,
current entries to the queue. Full reads can suppress individual pending
notices and cannot settle an uncertain dispatch.

Desktop task pills form a column in the retained task order and overlap when
the work area limits its height. Fixed row centers drive hover independently
of the paint order. Clicking the visible pill recalls the shared chat with
the original task ID.
The dock renders task status and title from the ledger without terminal capture.
When an owner confirms that an uncertain initial dispatch has no bound session,
the Manager removes it from the dock, notifications and workbench list used for
tab restoration. Live work and open decisions retain visibility. A missing turn
or failed read alone cannot establish this condition. The original receipt,
Bot history, execution reservation and reconciliation path remain intact.
The renderer remembers the split and selected task. Observation,
follow-up, stop and decisions continue through the original Manager and Runtime route.
Closing the pane stops only observation. The terminal button checks the original local
attach target and discovers available terminal apps on demand. The system default
opens when there is a single choice. An existing window or uncertain launch keeps
its original controller and identity. One-use attach receipts prove delivery,
with launch and teardown bound to the original process identity. Browser task panes provide task observation and follow-up. The original Runtime
owns its own capacity feedback and retry behavior for each Worker.

[machines](../internal/machines/service.go) keeps A's product task and B's isolated work
owner. Foreign work never enters B's resident chat, task list, notifications or Agent.
B alone owns its accounts/models/Worker configuration. No recursive delegation, Bot
migration, remote installation/helper or generic file synchronization is provided.
A persists a target-bound pairing intent/proof and pins B's identity before requesting
access. B's authenticated user approves the exact request; grants/decisions commit
atomically. A returns on admission and reads the original request on explicit check/page
entry. Pending peers have no work routes. Each direction requires independent authority;
browser cookies, loopback, network reachability and SSH do not authorize peer execution.

Peer start receipts retain the v0.38.2 JSON identity. The sender records the
wire digest before dispatch, including a nonblank placeholder for older Codex
receivers. The receiving peer strips the legacy field and commits the wire and
native digests with the authenticated source/task binding before starting work.
Receipt reads verify the original request and both identities across a restart.
The Runtime receives the assignment and uses its native workspace discovery.

Peer traffic rejects browser Origins and credential-following redirects. Plain HTTP
requires protected external transport. SSH uses system/private OpenSSH configuration
only as a one-way network channel; passwords/passphrases use transient askpass.
Established SSH recovery has capped backoff; explicit stop and authentication/host-key/
configuration failures fence automatic starts. Every recovered channel revalidates
original peer/pairing/Runtime identity without replaying pairing or task writes.
Network operations do not hold shared route locks or block local chat/controls.
Deleting a connection durably removes local profile/proof and resumes owned credential
cleanup under the original receipt without contacting B. Historical task routes survive;
a new same-name machine cannot inherit them. Unknown metadata writes require readback.

Remote paths are not A-local paths. Inputs resolve retained selected uploads, resident
Artifacts or owned Worker outputs; B stages authenticated task-scoped bytes. Outputs
require original task scope, metadata/digest checks and a private copy before opening,
readable offline. Adapter limits apply; cache cleanup protects active/unknown operations.

[Original URL challenges](../internal/backend/api/work_url.go) revalidate the original
pending native request before opening from the associated task. Reachable
HTTP(S) opens A's normal browser. Opening, webpage effects and the resident
Bot's native decision have independent receipts. Codex's bounded portal
supports B literal-loopback HTTP static forms with a supported POST on the exact original
URL. The owner derives target/hidden values; A supplies only scoped field values and
revision. It is not a general browser proxy. B-only hostname, multistep/GET/redirect/JS,
different-action, loopback callback, certificate/profile-state cases are unsupported.
No credential/browser-state migration or automatic tunnel claims completion for them.
Original URL receipts remain readable through the frozen binding without replacing work.

## Scheduling and message channels

[eventplan](../internal/eventplan/engine.go) owns durable clock schedules and
occurrences (`after`, `at`, `interval`, with explicit `until` deadlines).
[eventcallback](../internal/eventcallback/service.go) handles upgrades only.
The update catalog offers clocks, calendar reminders and exact cancellation.
The legacy context flag `eventCallbackAvailable` remains false. A cached creation
request can only look up an existing provider, ID and matching fingerprint.
It cannot create or renew a ticket, return credentials or schedule a clock.

Fresh installations create no callback database or listener. An existing
`event-callbacks.sqlite` retains the original provider, deadlines, unread
letters and wake receipts. Read queries do not run cleanup. Read-only recovery
allows inspection without dispatch, acknowledgment or ingress. Invalid stores
are left in place. Clocks, calendar reminders and native Worker messages remain
independent.

Only unexpired pending tickets require the write-only listener on the saved
`127.0.0.1` port. A missing or invalid address disables ingress. If the port is
busy, bounded retries use that same address. History remains accessible.
The host checks the token digest and original deadline before accepting a
letter. Browser requests and non-loopback peers are rejected. While ingress
is live, identical retries return the original receipt, and conflicting bytes
return HTTP 409. After the last ticket is used, revoked or expires, ingress
closes even without an active resident. HTTP retry is then unavailable.
A lost reply requires inspection of the original receipt. Old senders can
still contact another process occupying the port while the host is offline.

Burst deliveries coalesce inside a fixed window (default 2s) and enforce a
minimum wake interval (default 15s). The wake reminder is always English and
reports only the actual unread count, never embedding labels or letter bodies.
Busy or restarted residents retain unread letters and trigger a fresh wake when
idle again. Interrupted dispatch becomes `unknown`. The original owner must
reconcile the same delivery ID even if no tickets or letters remain. Release
the native receipt only after durable settlement. Letters are fetched in UTF-8-safe,
budget-bounded pages through `schedule` (`inbox` and `read` with a `letter:<id>` handle).
Auto-deletion of a letter is gated on transport-level tool delivery
confirmation (`OnDelivery` via `localipc`), so a mid-read disconnect or crash
preserves the unread letter for cursor resume or reread. Active tickets, unread
letters, total bytes, and settled history are bounded with automatic expiry
cleanup.

Clock wakes record their occurrence before submitting and check only their
original Runtime receipt. A busy admission leaves the same occurrence pending.
A clock wake with an explicit deadline expires before submission: Caelis limits
the wait for a Control connection and rechecks it before handing that
connection to the HTTP writer; Codex checks the deadline after acquiring its
native writer. Acceptance of a one-shot clock wake consumes it immediately,
while a clock interval schedules later occurrences.

Upgrade (`eventplan` v1/v2 → v3) preserves calendar reminders, explicit clock
schedules, and original unresolved wake receipts/grants, while cleanly
cancelling retired Notebook Shell and legacy conditional/collector plans
(`shell_observation_retired`) and stripping persisted shell commands. Retired
Shell observation interfaces (`dry_run`, `observe`, `when`, `test`, `events`)
are removed. Older care files are read only for original delivery and grant
retirement. Worker approvals, asynchronous questions and completion reports
still use their native ingress and original delivery identities. Only settled
callback receipts move out of the shared delivery log after their checkpoint;
Worker receipts remain with their producer. Desktop input owns its own
permissions and availability.

[textchannel](../internal/textchannel/control.go) provides shared `/approve` and `/answer`
controls with durable short references and immutable native option catalogs. Transport
buttons/replies bind only confirmed original card deliveries, never quoted prose or the
latest request. Decision claims persist before dispatch. Short-reference expiry supplies
no native decision; async question dismissal/expiry supplies no answer or authorization.
Marked-secret answers bypass ordinary Bot context/IM/mirroring; pending plaintext lives
only in memory and must be re-entered after restart. Provider transport still sees sent
plaintext; the host cannot infer secret markers from prose or promise Runtime secrecy.

App and Web read the full shared IM. The resident records each accepted human
prompt with the native conversation binding, original request ID, authenticated
input surface and admission order. A new remote pairing gets its own binding.
Ordinary channel prompts and steers select their paired destination. An accepted
main composer or native capture prompt selects local delivery. Only a paired
owner's `/r` or `/refresh` can select a new destination without a prompt. The
host checkpoints that explicit handoff with its own input identity and captures
the current publication boundary. It preserves earlier request ownership,
native receipts and work. If a resident assistant item is streaming in the
current turn, the new generation records its native item and turn IDs. Only
its completed version can cross the boundary. The transcript keeps its first
display time. Reselecting the same binding keeps the generation
and any eligible Weixin continuation. Other commands, decisions, observation,
drafts, and native Worker and scheduler inputs leave the destination alone.
An upgraded profile starts with local delivery. A newer uncertain cross-surface
input fences remote pushes while native evidence settles the original receipt.
An unavailable or uncommitted route checkpoint also fences delivery and keeps
the queued generation. Recent accepted receipts stay in a bounded checkpoint.
Older accepted IDs keep a compact indexed digest for exact replay prevention.

Telegram and Weixin keep independent durable inbox/outbox ledgers. Business
output uses the destination active for new shared IM items, including late Worker
results. The adapters attach the original native conversation to output and
receipt evidence. Enqueue and send admission check the destination generation.
Publication at the admission timestamp uses the native item ID to distinguish
output already seen before dispatch. A switch retires old unsent parts silently and retains original attempt receipts.
The original transport handles command feedback and existing approval callbacks.
After a destination change Telegram may remove stale buttons on the confirmed
original question message, using its recorded pairing and message ID.
Repeated Telegram updates with a handled receipt never re-enter the current
short-code resolver. Captions, forwarded messages and quotations are checked
for private answers before the inbox is persisted or a file is fetched.
Weixin keeps small ledgers inline. If receipt history would overflow the
4 MiB checkpoint, v3 stores the original input and output identities in 64
content-addressed buckets of up to 2 MiB each. The writer confirms the pages
before publishing their index and collects unused files only after commit.
A missing or damaged page blocks this channel and preserves the checkpoint.
Unchanged polls reuse confirmed pages. An update handoff rechecks the root
and referenced files on disk, including any changed generation. Keep the
root and its payload directory together. Older readers cannot open v3.
Channel limits keep their own budgets and do not redirect output.
Authenticated ingress commits before cursor advance; accepted/unknown sends never replay.
Both channels require a nonempty ID and state for each durable input. An
empty or null receipt blocks that channel before dispatch can resume. Only
an explicit deferral allows an indexed ordinary input to be submitted later.
Callback/control/ordinary input and output loops remain independent. Telegram pairs one
private chat with desktop confirmation and coalesces edits under rate limits. Weixin is
a paired-owner private channel with an owner-input window, bounded allowance and expiry;
Desktop/TG input does not refresh it. Weixin admits commands in inbox order
even when a later input in the same receive batch already owns the window.
Only the current window can release held parts or spend its allowance.
The inbox retains bounded iLink image/file
references until dispatch, downloads only from the Weixin CDN, and uses the same
private attachment store and native prompt inputs as desktop uploads. Text and
attachments retain their order in the native prompt. A failed attachment rejects
the whole message and keeps its original receipt. The shared-IM spool prioritizes decisions/questions
and results over progress. Explicit excerpts cannot acknowledge full bodies; `/r` resumes
only eligible unattempted content from bounded current IM. Native options stay complete.
Channel failures/budgets cannot alter other output or execution authority.

Only recognized controls bypass ordinary chat admission. A leading slash alone
(for example, in an absolute path) does not identify a command. Worker approval
cards are not user-facing controls. The resident Bot preserves the original
request identity, owner, pending state, native option IDs and receipts while
handling them through the Runtime route.
The channel host handles controls without submitting a turn. `/status` uses
the resident execution readback and the owned active Worker count. Only the
active Codex ChatGPT adapter can supply subscription percentages. It reads
[`account/rateLimits/read`](https://developers.openai.com/codex/app-server/)
using the pinned v2 response schema, selects the Codex bucket or legacy single
view and reports each valid window separately. Context tokens, credits and
missing values never become quota estimates. `/model` uses the desktop catalog
and conversation selection path for that connection. Owner-bound page codes
expire on navigation, restart or after ten minutes. Confirmation consumes the
draft once and rechecks the current selection and offered parameters.

Telegram uses [inline keyboards](https://core.telegram.org/bots/api#inlinekeyboardbutton)
with short opaque callback data and [edits the confirmed message](https://core.telegram.org/bots/api#editmessagetext).
Native choices bind to the original private pairing, message, request, visible
scope and issued short reference. The final keyboard follows confirmation of
all earlier parts. The host checks every part's message ID and digest before
binding the card. If a native card exceeds the private edit cache limit,
only the confirmed button part is retained for status edits. A Worker
history entry or a missing card cannot confirm an uncertain decision.
Only the original resolution can replace that status. Unsupported or
ambiguous ACP operations and incomplete Codex diffs stay on desktop.
Weixin uses explicit numbered plain-text commands. Both adapters resolve the
same native choices and original receipts. The host accepts the previous
Weixin question digest for upgrade reconciliation only.

Desktop and Web keep the shared History scrollport and Markdown flow. Inline
Express blocks and owned card files have stable slots. A shared IntersectionObserver
selects the viewport and up to 12 neighboring slots per side within 2,000 CSS px.
Visible surfaces take priority over React transitions for the nearby cards.
ResizeObserver records the measured size for eviction. Reading uses the first
visible block's scroll coordinate, including when an earlier page arrives during
a gesture. ChatScroll retains ownership of following the tail. Focus stays on
mounted controls. Edited bindings live in the slot until it leaves history.
Hiding the window releases temporary controls and retains mounted root Form
editors. After viewport eviction, the slot reuses the resolved form key so the
first render can consult the current submission outcome. History owns requests
and receipts. An inline Form's display ordinal never selects a receipt. Source
positions that could submit under the original six-slot parser keep their original
reply and slot hash. Other positions use a versioned reply and source offset.
A Form looks up exactly one identity. File-backed Forms retain their file keys.

[React Activity](https://react.dev/reference/react/Activity) keeps hidden DOM
and cleans up effects. CSS content visibility still creates the SDK model.
[TanStack Virtual](https://tanstack.com/virtual/latest/docs/api/virtualizer),
[React Virtuoso](https://virtuoso.dev/react-virtuoso/api-reference/virtuoso/)
and [Virtua](https://github.com/inokawa/virtua) provide MIT-licensed list
virtualization. One list item can contain a hundred cards. Adopting a list
virtualizer here would require splitting Markdown into rows and coordinating
another owner of dynamic measurement and scroll position. The observer approach
keeps the existing row keys, paragraph order and pagination, with one lightweight
DOM slot per card. It does not virtualize prose or the Markdown parser.

Telegram and Weixin share a budget of 12 inline and owned file cards per reply.
Both use a static Markdown projection through the pinned desktop compiler and catalog. The packaged projector runs
without a browser or OS capabilities and reads only owned card handles. It
renders initial display data, with no event bindings. Telegram uses the existing
rich Markdown and HTML fallback. Weixin carries Markdown in an iLink text item.
Projection precedes splitting and uses the original message and delivery ledger.
An interrupted owned file card gets one retry from the bytes already read,
with a fresh interpreter and the same per-render budget. Weixin checks
settled delivery receipts before projecting the card again.

## Plugins, desktop context and presentation

[Plugin packages](../internal/plugins) are reviewed immutable portable bytes selected
only for Bot. Offline marketplace metadata requires a separately approved hash inventory;
an index or install-by-default claim grants no trust. No install hooks, arbitrary Git/URL
fetches or global Codex marketplace registration run during install. MCP discovery does
not call tools; service claims do not extend built-in approval exemptions. Generation-
fenced relays inject write-only private credentials only at dispatch, cap responses and
block redirects; unknown tool effects are not retried. Hosted service implementation is
publisher-owned and cannot be byte-pinned by a local package hash.

The plugin manager checkpoints the last explicit selection revision separately
from automatic package staging. Caelis records the selection included in
creation and journals later changes with the configuration operation. On
restart, binding local tools cannot acknowledge an unapplied selection. When
Caelis becomes active, Bot applies the outstanding selection to the retained
Session. Unknown writes recover by original receipt, and admission requires
public configuration readback. A later Host edit does not renew an already
settled request. Older catalogs without explicit revision evidence do not
authorize a write on attachment.

The app consumes Notebook plugin registration requests from `bot-core` through
the same package manager as Settings. Private operation receipts fence replay.
The workspace exposes a derived result by request ID. Once that result is
recorded, the submission slot is free even when the outcome is unknown.
The private `Plugins` directory retains checked generations, package data,
registration and request receipts at the shipped paths across upgrades and
rollbacks. Account credentials retain their existing scope.

Caelis owns its complete Desktop World MCP/Skill source and native App × Turn approval,
execution and recovery; Bot supplies no proxy, installer, switch or alternative authority.
Codex receives no DTW from Bot. OS Accessibility/Screen Recording consent remains
independent. Shared mouse/focus input is not an independent background input device.

OS adapters own nonactivating surfaces, hit masks, drag, Space/display changes, logical
geometry, capture and permissions. Native coordinates use primary-display bottom-left,
Y up; saved scale is independent of pixels/DPI. Three.js owns model/mixer/local poses
and GPU disposal. Visible chat portraits share a per-document worker and
load the selected built-in GLB on demand. A static PNG covers startup and
unavailable rendering. See [portrait lifetime](model-portrait-probe.md). Character contracts and
provenance live in [content packs](content-packs.md), independently of conversation/task
identity. The shared pet passes activity, touch, gestures and pointer context to the
selected presentation. Each model owns its mixer and pose layers. Changing
characters releases the existing props and animation state. All four bundled
Caelis outfits share a verified skeleton, hand pose data and fitted body. After decoding
all fabric maps and checking bind matrices, the renderer swaps only clothing
and accessories. The build emits one shared actor plus standalone clothing and headwear GLBs.
The generated versioned catalog binds each original outfit to its parts. Imported
GLBs declare items in root extras.caelis. ZIP manifests index and pin the files.
Native verification checks the rig before admission. The loader binds compatible
layers to the actor or mounts a rigid accessory on its head. The running mixer, body, facial weights and any prop receipt
stay on the original actor. Failed or superseded loads keep that actor visible.
Context records source, freshness and unknown fields. Foreground is not task binding.
Local idle/attention and independent bounded pass-through props use no idle model.
User input and pending decisions preempt decoration; hide/Space/disposal reclaims props.

The native appearance registry saves an explicit costume or character selection
and resolves retired built-in selections (including the former local-time auto
outfit) to the fixed default outfit without rewriting existing manual choices.
Appearance keeps a local trial until confirmation. The registry admits only
compatible enabled slots alongside complete selections. A single selection write
publishes the resolved key to native windows. Web tabs signal invalidation and
read their own authenticated state. The portrait worker and pet resolve the
same pair through the character loader and discard superseded work.
The renderer measures visible quiet time with a monotonic clock. Only a late-night
idle Caelis pose can drift off. The host combines resident activity with confirmed
Worker activity from the existing watchlist, even for unpinned work. New message
identities stay native. The pet receives only an activity edge. Sleep reduces
the frame budget and holds a single frame under reduced motion. The renderer
schedules no background work.

Chat/settings retain independent windows and drafts; closing a native sheet/window grants
no action. Capture owns immutable bytes, opaque handles and independent receipts; only
confirmed annotated selections send, with negotiated image support checked at dispatch.
On macOS, DTW checks Accessibility and Screen Recording in its own execution
context. Bot cannot infer DTW access from its own permission snapshot. Bot uses
ScreenCaptureKit for manual screenshots. A declined Settings request leaves
navigation to the user. Automation opens System Settings only. Actual Apple
Events target a local Worker terminal when opening or managing its window.
Notification consent follows an explicit request or an eligible alert.
Startup and permission reads never request access. Enabling a feature never resets TCC.
Explicit permission
repair targets one category/current bundle, without Full Disk Access or database edits.
Streaming/reduced-motion/visibility policies affect presentation only. Final text stays
exact; controls and approval/Stop facts never wait for animation. Safe Markdown disables
raw HTML/remote image loads. OS alerts use real reminder content or current decisions,
not raw errors, ordinary replies or completion-only facts; clicks only open the app.

## Headless network and managed update boundaries

`serve` assembles the same application without native windows; disconnecting a browser
cannot cancel work. [websurface](../internal/websurface/routes.go) exposes a fixed product
operation allowlist, bounded snapshots and scoped file transfer, never arbitrary RPC/shell.
Direct local trust requires a loopback listener, actual loopback peer and exact allowed
Host/Origin. Writes retain CSRF/custom-header checks; forwarded headers grant no trust.
Nonlocal clients pair using a private short-lived one-use code, never a URL/log value.
Remote grants expire after inactivity; expired grants cannot revive. Peer authorization
is separate. A proxy/SSH forward that hides remote source must use `--require-pairing`;
the optional host-loopback relay uses a private proof and has no execution authority.
No NAT address or origin string proves a forwarded client is local.

[Managed updates](../internal/managedupdate/contract.go) use one stable same-user launcher,
private canonical installation and external profile. Code rollback never rolls back user
state. Inherited process locks prevent another launcher taking a live child's ownership.
Containers are image-managed; system/read-only installs cannot self-install. Production
trust is a pinned Ed25519 key and fixed release feed. Exact signed manifest bytes bind
platform/source/version, executable pins and every archive member; traversal, links,
unexpected members, hashes/modes/size or architecture mismatch fail before old work closes.
QA trust is explicit and separate from production; missing metadata is not a valid offer.

Browser commands accept server-issued offers and original operation IDs, never arbitrary
URLs, executable paths, shell strings or keys. Automatic checks and downloads require
a subsequent user action to restart. Idle-scheduled installs wait for active work,
pending decisions and live questions, including cards on unloaded transcript pages.
Completion of a running Worker cannot clear a concurrent input whose own
receipt is still unresolved. Idle maintenance waits for that receipt too.
Restart preparation freezes new work on every retained resident and waits for
connection changes to settle. A paired channel keeps the original ordinary input
when a resident pause or restart gate refuses it before dispatch. Once dispatch
is uncertain the channel reconciles the original receipt without resubmitting.
Failed preparation restores admission. The Web Install and restart action stops the current Bot
conversation and checkpoints original Worker owners and unresolved receipts.
Codex and Caelis Workers with independent native owners keep running. An active ACP
child that still needs the Bot's stdio connection must settle before it can detach.
Both modes join channel loops and checkpoint their state. The launcher confirms health
from the new running identity and retains the original transaction across disconnects.
Rollback changes code only. Bundled Caelis updates use public native service selection,
never kill/downgrade a shared Host; deferred Host activation remains visibly pending.
macOS release trust additionally requires Developer ID, hardened runtime, timestamp,
notarization, stapling and Gatekeeper acceptance; signed-only is not notarized.
