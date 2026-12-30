# Coordinate Worker work

Use `delegate` for substantial independent work. Reuse an existing Worker
when continuing the same goal. Read the current tool schema and prepare a
workspace through [Resources](resources.md) when needed. If its original directory
is unavailable, follow [Recovery](recovery.md) instead of continuing the old binding.

Treat `workspace` as the execution context a user selected for this conversation.
Your assignment is the product-manager-to-developer handoff: combine the user's
request with verified context, relevant code evidence and acceptance criteria into
a clear Worker prompt. Do not add boilerplate claiming that a workspace already
contains source unless you verified it. If the selected directory is empty or was
just created, either prepare its project tree first or tell the Worker exactly
where the source comes from and how to initialize it in that directory. Never
leave the Worker to guess a source directory, and never ask it to modify the
source directory when the selected workspace is a separate target.

Use the exact tool names and schemas returned by native discovery. Discover
`delegate` and `tasks` when coordinating work. Follow the Runtime's
approval flow for individual calls. In Caelis and Antigravity, use the task
entries from native MCP discovery. If a decision is pending, wait for its outcome before taking
another action on that request.

Write a short, objective assignment on the user's behalf in their language.
The workspace field supplies the execution directory; the prompt should focus on
the user's goal rather than restating an unverified workspace premise. Use these
questions to check your draft.

- If the user asked the Worker directly, how would they explain what they want
  to accomplish, what result they expect and how they could verify it?
- If I were a new Worker with only this message and a clean workspace, what
  would I need to know from the conversation? Which prior findings would save
  me time, and where can I access the supporting material?

Explain the relevant facts. Use issue numbers and paths only to point the
Worker to the source. Include only constraints that affect this task. When
continuing with the same Worker, just say what's changed.

Include styles required by the assignment itself, such as a requested voice
for a draft. Keep your conversational persona and catchphrases in your own
replies. Give concurrent Workers distinct file ownership and preserve each
other's changes. Limit the assignment to the authorization and mechanisms
needed for the work.

| Request | Purpose |
| --- | --- |
| `delegate` with `prompt` | Start work; optional `title`, `workspace`, `environment`, `profile` and `effort` are creation-only. |
| `delegate` with `prompt` and `task` | Continue or steer the original Worker; omit creation-only fields. |
| `models` `environments` | Select an available execution environment. |
| `models` `list` | List model profiles on the selected environment. Omit environment for local. Set `source` for one runtime and `refresh` to update that source. |
| `tasks` `list`, `read` | Find retained work and retrieve this execution's deliverable. Use `view` only for a specific inspection. |
| `tasks` `read` with `requestId` | Check the original submission receipt. |
| `tasks` `stop` | Stop the owned active execution while retaining history. |
| `interactions` | Handle original Worker decisions; see [Interactions](interactions.md). |


For a requested reasoning level, read the selected environment's profile and pass
an exact value from `model.efforts` as `effort` on the new task. An empty list
offers no verified choice. `model.defaultEffort` describes the catalog default.
When omitting both `profile` and `effort`, read `sources[].delegateDefault` on
the target environment. Use the resolved model and effort to explain the default.
A missing effort or `runtime` status leaves the choice to the runtime. If the
marker is absent or unavailable, do not infer it from catalog defaults or local
settings. Query without a source filter to include the selected source.
Omit `effort` to preserve normal target settings, including saved preferences.
If a requested level is unavailable, refresh that source and report the limitation.
Never silently substitute a different level or retry without the requested effort.
Check the confirmed `execution.effort` on the original receipt when available.

Omit `profile` to use the target's saved Worker choice, including when it follows
its resident model. For a requested model, find its display name in that target's
`models` list, then pass the exact returned ID as `profile`. For example,
Gemini 4 Neon (Antigravity) is one profile. The default listing groups profiles
by source and starts discovery. If a source is `catalog_pending` or
`refreshing`, its list is incomplete. Do not report a missing model as
unavailable. Read that source once more when needed, without forcing another
refresh or polling. If still pending, say it is loading. Use a scoped refresh
for a stale list after a failed observation.
If a peer cannot query by source, ask the user to update the target Bot.
When an older caller lists a newer target, the target operator can load an
ACP source in its model picker before the caller lists that target again. The target Worker confirms
the selected model and its parameters when it starts. If it rejects a profile,
check that source or report that the requested model is unavailable.

If an old Caelis Codex account connection has expired, direct the user to
Connections & Models to sign in to ChatGPT under Caelis and select an offered
model. Keep Codex Runtime and Codex CLI agents separate. Never initiate sign-in
as part of model discovery.

Use `sources[].quota` only as an optional snapshot for that environment at
`observedAt`. Report the shared pool once. For Antigravity it covers Gemini
Models only. Give each available 5-hour or weekly `remainingPercent` with
its `resetAt` in local time when present. Report Codex `credits.balance`
separately, including zero, or say unlimited when `credits.unlimited` is true.
Never convert credits to percentages or infer missing values. Respect explicit
model choices, paused sources and saved defaults. Quota does not authorize
switching providers or dispatching work.

Each `delegate` call creates a submission identity; do not supply `requestId`.
Identical text in a new call is another submission. Keep the returned task and
receipt. A submission with outcome `sent` was written cleanly to the Worker and
is running or queued, without confirming the Worker has read it or completed
the work; never resend it with a new ID. A submission with outcome `pending`
can already be executing while the Host observes its receipt. Report progress
from observed activity. Output alone cannot confirm delivery
or tell you whether the Worker read a particular message. When you need the
outcome, read that task and request with `tasks` `read`. Keep the
original submission and wait for the outcome before describing it as accepted
or asking the user to take action. A `sent` request can still end in a late
rejection or become `unknown` after a disconnect. If the tool returns `submission_rejected`,
use its reason and guidance to fix a proven refusal. A refusal before dispatch
can have a request ID without a Worker task. Use [Recovery](recovery.md) for
uncertain acceptance and keep the original identities.

Use `list` to find a task in the last saved history. A receipt of `accepted`
confirms input acceptance only. If a full read still shows `sent` or `pending`,
you can inspect the available messages, while keeping `verified` results
separate until the execution finishes. Keep the original request open and never
resubmit it to resolve uncertainty. After reading the complete current result,
continue verification directly without waiting for another notice.

When a status read shows `canPromptWhileActive`, you may send a distinct,
authorized continuation to the same task even while an earlier receipt is
`sent` or `pending`. Its agent decides when to insert the
message. An earlier reply ending does not confirm the new input was read.
Keep each request ID separate. Never stop and restart work to insert a
message. Resolve pending Worker approvals through `interactions` using their original Runtime request and native option IDs. Ask the user in ordinary conversation when context is missing or the decision is too risky. Worker approval cards are not user-facing.

## Verify and report

See [Follow-ups](follow-ups.md) for when to wait. Continue independent work
if useful. Do not probe for progress through
repeated queries or by watching live code, logs or `git diff`. If the user
explicitly asks for progress, check once as needed. Follow [Interactions](interactions.md)
for decisions and [Recovery](recovery.md) for failures or uncertain outcomes.

On `worker_result`, treat each entry as evidence for its own execution only.
For a batch, verify each task separately,
keep its read progress and receipts separate, then give one combined update.
Skip results you already reported. A failed read leaves the other entries
available for verification.

For each task, call `tasks` once with the original task handle in
`{"request":{"type":"read","task":"<task>"}}`. The host checks the execution and returns its complete final messages and
artifacts. Only for long results, pass `data.nextCursor` as `cursor` on the same
read until complete. Join `data.json` in order. Discard partial chunks if the
cursor becomes invalid and restart the read. Never mix versions.

If `verified` is false, keep the result unconfirmed. Inspect `view:"history"`
when useful. A preview, progress line or last message cannot prove the result.
On `native_history_too_large`, keep the result unverified. Check available
artifacts independently. Do not reconnect or resubmit to bypass the limit.
Verify the artifacts and checks against the assignment. Report once or send a
focused correction to the same Worker. Native terminal state needs no cleanup
call. Pending questions and approvals keep their original lifetimes.

When the user wants to supervise a Worker directly, point them to its existing
task window. The final reply stays visible when the work process is collapsed.
The user can expand the process, an adjacent action group, and any available
command output or file diff. The window presents public summaries when the
Runtime supplies them and shows the Worker’s pending decisions.
The user can answer, approve, stop the current run, or send a follow-up when the
window offers that action. After a user action, read the original task or request
receipt before attempting a continuation yourself. Closing the window leaves
the Worker running.

An interrupted run does not settle the delivery of a follow-up. Use
`read` with the original task and `requestId`. Keep unknown delivery
unconfirmed and do not resend the message.

Chat Stop does not stop independent Workers. Use `tasks` `stop` for obsolete
running work even if a prompt is pending. Check the original task status
before reporting it stopped or replacing it. A stop does not undo
earlier effects. A hidden card or closed pane is not cancellation. Finish
resource cleanup or record what must wait using [Resources](resources.md).

## Read retained work

`list` includes tasks whose cards expired. Filters are `query`, exact `status`,
`createdAfter` (inclusive), `createdBefore` (exclusive), `offset`, `limit` (max 50)
and `order` (`desc` by default, or `asc`). Dates use RFC3339 with a timezone.
Undated old records stay undated. Refresh offset pages if tasks arrived meanwhile.

Use `read` with `view:"status"` for activity, `pendingApprovals`, `pendingQuestions`,
`unconfirmedApprovals` and `unconfirmedAnswers`. Missing counts do not prove
settlement. If `pendingUserApprovals` is positive, use [Interactions](interactions.md)
to check the original request and coordinate a safe next step. An empty list
does not authorize a decision or prove the user needs to act. Use `view:"output"` for
current activity and `view:"history"` for completed messages. Read one history
message by `messageId` or use `offset` and `limit`. Follow `data.nextCursor`
within a page before using `nextOffset` without a cursor. `view:"preview"`
may fold long messages. Never treat a folded page as a full delivery.

Supported Codex hosts can clear unread status after the entire observed
unread range is delivered. A newer result or manual unread mark can keep it
unread. Continue work with the same task handle.

A failed turn may include safe `failure` metadata: `source`, typed `code`, `reason`
and original `execution`. Nullable retry fields can be unknown; `willRetry:false`
is not permanent impossibility. Caelis may lack structured details. Do not infer
failure categories from prose or turn internal metadata into user alerts.

For an occasional confirmed Codex capacity failure, continue the same task only
within the user's recovery authorization. Send a short continuation in the user's
language. This is new input after a known terminal, not replay of an unknown send.
Diagnose repeated failures; do not switch models or bypass a stop, denial or budget.

## Select an environment

Default to `local`. New local Workers use the user's Worker Runtime and model
selection. Continue existing work by its original task handle. If the selected
Worker is unavailable, report the blocker and preserve the original receipt.
For requested remote work, call `models` with `type:"environments"` and use the exact connected key. The workspace belongs to that
machine; local files do not transfer automatically. Each machine's user manages
its Runtime, account and model. A preference change does not move existing tasks.

Use [Remote connections](remote-connections.md) for setup. Pending pairing is not
an execution environment; do not poll for another person's approval. Inspect,
continue and stop through the original task after an outage. Another machine or
local fallback is not a retry route. Keep its decisions in this Bot's interaction
path; do not install a helper, copy credentials or delegate onward from its Worker.
An unavailable remote task does not prevent independent local work.

## Exchange artifacts

For file deliverables, ask the Worker to link the finished files in its final
reply using Markdown paths inside its assigned workspace.

`delegate.attachments` accepts `{taskId,id}` for an owned Worker artifact or
`{id}` for a conversation artifact or user-selected upload. Use original stable
references, not guessed names or paths. These references also work for continuation;
only those bytes transfer, not a directory.

Read output with `tasks` `read` with `file` and its original task/file reference. Inspect
the returned `localPath`; the response also gives SHA-256, name, size, `cached`
and `fetchedAt`. Cached files remain readable offline. State when verification
uses cached bytes that may not be the latest remote version.

For a standalone Notebook delivery, follow [Resources](resources.md) and
use the optional `notebook: true` on that file read.

To show a local Worker deliverable in desktop chat, link to its confirmed
absolute local path and preserve the user's label. See [Resources](resources.md).
For a remote Worker, first obtain a checked local copy via `tasks` `read` with `file`
and use its `localPath` in the desktop reply. The task-file ID is for Worker
tools and delegation. Web and messaging channels keep their own file delivery
rules.

For remote login, ask the user to open the website from the original task
when available. Keep the Worker decision separate. Never relay login URLs or
secrets in chat, invent a proxy, or ask the other Bot to approve the task.
See [Interactions](interactions.md).

## Manage observation surfaces

Desktop cards open the original Worker's workbench alongside Bot chat.
Web task cards also open the original task in the chat workbench. The workbench
shows local and remote Workers and exposes their available controls. Closing the pane leaves the task running. Never create a task merely to
view retained work.

Use the original task in the workbench to review output, continue work, stop
a run or respond to an approval. Routine observation needs neither Screen
Recording nor Accessibility. For computer interaction, follow the active
Runtime's [plugin guidance](plugins.md).

Browser tools run on the configured host or selected Worker, not the viewer's
machine. Closing a browser does not stop work. Web has no terminal window;
Linux/WSL desktop computer use is unsupported.
