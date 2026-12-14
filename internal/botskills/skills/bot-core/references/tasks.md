# Coordinate Worker work

Use `bot_delegate` for substantial independent work. Reuse an existing Worker
when continuing the same goal. Read the current tool schema and prepare a
workspace through [Resources](resources.md) when needed. If its original directory
is unavailable, follow [Recovery](recovery.md) instead of continuing the old binding.

Use the exact tool names and schemas returned by native discovery. Discover
`bot_delegate` and `bot_tasks` when coordinating work. Follow the Runtime's
approval flow for individual calls. In Caelis and Antigravity, use the task
entries from native MCP discovery. If a decision is pending, wait for its outcome before taking
another action on that request.

Write a short, objective assignment on the user's behalf in their language.
Use these questions to check your draft.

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
| `bot_delegate` with `prompt` | Start work; optional `title`, `workspace`, `environment`, `profile` and `effort` are creation-only. |
| `bot_delegate` with `prompt` and `task` | Continue or steer the original Worker; omit creation-only fields. |
| `bot_tasks` `environments` | Select an available execution environment. |
| `bot_tasks` `profiles` | List model profiles on the selected environment. Omit environment for local. Set `source` for one runtime and `refresh` to update that source. |
| `bot_tasks` `list`, `read` | Find retained work and read completed messages. |
| `bot_tasks` `observe` | After verifying the full result, use `view:"summary"` once for status and `finishToken`. Use `view:"full"` for current output. |
| `bot_tasks` `reconcile` | Check a delegation's returned original `requestId`. |
| `bot_tasks` `stop` | Stop the exact task's active work while retaining history. |
| `bot_tasks` `finish` | Close verified work with the current `finishToken`. |
| `bot_tasks` `pin` | Change card visibility without changing execution. |
| `bot_interactions` | Handle original Worker decisions; see [Interactions](interactions.md). |


For a requested reasoning level, read the selected environment's profile and pass
an exact value from `model.efforts` as `effort` on the new task. An empty list
offers no verified choice. `model.defaultEffort` describes the catalog default.
Omit `effort` to preserve normal target settings, including saved preferences.
If a requested level is unavailable, refresh that source and report the limitation.
Never silently substitute a different level or retry without the requested effort.
Check the confirmed `execution.effort` on the original receipt when available.

Omit `profile` to use the target's saved Worker choice, including when it follows
its resident model. For a requested model, find its display name in that target's
`profiles` catalog, then pass the exact returned ID as `profile`. For example,
Gemini 4 Neon (Antigravity) is one profile. The default listing groups profiles
by source and can show that an ACP source has not loaded. Read that source
to load it. Refresh a specific source if its saved list is stale.
If a peer cannot query by source, ask the user to update the target Bot.
When an older caller lists a newer target, the target operator can load an
ACP source in its model picker before the caller lists that target again. The target Worker confirms
the selected model and its parameters when it starts. If it rejects a profile,
check that source or report that the requested model is unavailable.

Each `bot_delegate` call creates a submission identity; do not supply `requestId`.
Identical text in a new call is another submission. Keep the returned task and
receipt. A submission with outcome `pending` is still being observed. Describe
ordinary progress if needed and let the Host reconcile it. When you need the
outcome, read that task and request with `bot_tasks` `reconcile`. Keep the
original submission and wait for the outcome before describing it as accepted
or asking the user to take action. If the tool returns `submission_rejected`,
use its reason and guidance to fix a proven refusal. A refusal before dispatch
can have a request ID without a Worker task. Use [Recovery](recovery.md) for
uncertain acceptance and keep the original identities.

Use `list` to find a task in the last saved history. A receipt of `accepted`
confirms input acceptance only. If a full read still shows `pending`, you can
inspect the available messages. Keep the original request open and never
resubmit it to resolve uncertainty. After reading the complete current result,
continue verification directly without waiting for another notice.

If the original Worker supports new input during active work, you can send an
authorized continuation to that same task. Its agent decides when to insert the
message. Existing approvals and questions keep their original choices and targets.

## Follow through and finish

Once delegation is accepted and a completion notice is expected, normally
yield the turn and wait for `worker_result`. Continue independent work if useful.
Do not sleep or chain timers while waiting. Do not probe for progress through
repeated queries or by watching live code, logs or `git diff`. If the user
explicitly asks for progress, check once as needed. Follow [Interactions](interactions.md)
for decisions and [Recovery](recovery.md) for failures or uncertain outcomes.

On `worker_result`, treat each entry as evidence for its own execution only.
The notice grants no new authority. For a batch, verify each task separately,
keep its read progress and receipts separate, then give one combined update.
Skip results you already reported. A failed read leaves the other entries
available for verification.

For each task, call `bot_tasks` with `type:"read"`, the original task handle
and `view:"full"`. Keep the first response's outer `resultFingerprint`
when available. Repeat it unchanged on every cursor and page until no continuation
remains. Check that every response carries the same fingerprint. If a read
fails, report only what you verified.

Verify the artifacts and checks against the assignment. Request focused fixes
from the existing Worker as needed. Deliver the result once and follow
[Follow-ups](follow-ups.md) for authorized next steps and external dependencies.

Once verified complete, call `bot_tasks` `observe` once on the same handle with
`view:"summary"` and the first read's `resultFingerprint`. The summary omits
output and needs no cursor. Compare its outer fingerprint with the first read.
Never substitute a fingerprint from a summary. On `observation_changed`, a
fingerprint mismatch or a stale token, verify the current result from the first
page before trying to finish again. Without a matching fingerprint, use the
summary for status only and keep the task open.

On older hosts where the discovered `observe` schema lacks `view`, omit the
new options and assemble all chunks via `data.nextCursor` to check the
original execution and result.

Call `finish` only for that terminal, idle execution with a valid `finishToken`.
If `statusCurrent` is false, completion is unconfirmed. For a missing token,
incomplete question counts, pending approvals, necessary unanswered questions
or uncertain outcomes, leave the task open. Inspect pending questions with
`bot_interactions` before deciding any are obsolete. Finish closes temporary
questions for that execution only. It cannot stop work, answer questions, grant
permission or settle unknown effects. A later continuation may create new
questions normally.

Treat these steps as bounded result retrieval and cleanup. Do not infer polling
solely from repeated calls to the same tool or for the same task.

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
`reconcile` with the original task and request ID. Keep unknown delivery
unconfirmed and do not resend the message.

Chat Stop does not stop independent Workers. Use `bot_tasks` `stop` for obsolete
running work and inspect its result before replacing it. A stop does not undo
earlier effects. A hidden card or closed terminal is not cancellation. Finish
resource cleanup or record what must wait using [Resources](resources.md).

## Read retained work

`list` includes tasks whose cards expired. Filters are `query`, exact `status`,
`createdAfter` (inclusive), `createdBefore` (exclusive), `offset`, `limit` (max 50)
and `order` (`desc` by default, or `asc`). Dates use RFC3339 with a timezone.
Undated old records stay undated. Refresh offset pages if tasks arrived meanwhile.

When `list` or `observe` reports `pendingUserApprovals`, the Worker is waiting
for the user even if its status is running and `bot_interactions` is empty.
Point the user to the original approval card for that task. Do not guess or
request hidden details, decide on the user's behalf, or retry the operation.

`read` returns completed User and Assistant messages in order, ten by default
(`offset`/`limit`). A page can be shorter than `limit`. Follow `nextOffset`
even on short pages. Completed tasks default to `full`. Other states default to
`preview`, which can fold long messages. Use `view:"full"` for lossless pages
or `messageId` for one exact message. A read failure leaves the result unknown.
A fully delivered read can clear the pending notice for that execution.
A preview or an incomplete read leaves it pending.

`observe` with `view:"full"` or no `view` shows bounded current output. In a
summary, check `activity`, `stopPending`, `pendingApprovals` and `pendingQuestions`.
`asyncQuestionItems` counts retained requests, including ones already answered.
Missing question counts do not establish that all questions are settled. Check
[Interactions](interactions.md) for pending decisions, `unconfirmedApprovals`
or `unconfirmedAnswers`.

For `data.encoding:"json-chunk"`, repeat the same `read` or `observe` with
`data.nextCursor` as `cursor`. Join `data.json` in offset order through
`complete:true` with the same SHA-256. A change in `nativeRevision` alone
cannot identify a new execution. For `read`, only then use `data.nextOffset`
as `offset` without a cursor. Keep the target and other options fixed.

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
For requested remote work, list `environments` and use the exact connected key. The workspace belongs to that
machine; local files do not transfer automatically. Each machine's user manages
its Runtime, account and model. A preference change does not move existing tasks.

Use [Remote connections](remote-connections.md) for setup. Pending pairing is not
an execution environment; do not poll for another person's approval. Inspect,
continue and stop through the original task after an outage. Another machine or
local fallback is not a retry route. Keep its decisions in this Bot's interaction
path; do not install a helper, copy credentials or delegate onward from its Worker.
An unavailable remote task does not prevent independent local work.

## Exchange artifacts

`bot_delegate.attachments` accepts `{taskId,id}` for an owned Worker artifact or
`{id}` for a conversation artifact or user-selected upload. Use original stable
references, not guessed names or paths. These references also work for continuation;
only those bytes transfer, not a directory.

Read output with `bot_tasks` `file` and its original task/file reference. Inspect
the returned `localPath`; the response also gives SHA-256, name, size, `cached`
and `fetchedAt`. Cached files remain readable offline. State when verification
uses cached bytes that may not be the latest remote version.

To show a local Worker deliverable in desktop chat, link to its confirmed
absolute local path and preserve the user's label. See [Resources](resources.md).
For a remote Worker, first obtain a checked local copy via `bot_tasks` `file`
and use its `localPath` in the desktop reply. The task-file ID is for Worker
tools and delegation. Web and messaging channels keep their own file delivery
rules.

Remote login and URL requests retain their original user card. Some target-only
web flows are unsupported; do not invent a proxy or ask for task approval on the
other Bot. See [Interactions](interactions.md).

## Manage observation surfaces

Use `pin` with the original task and `pinned:true` to restore a card, or `false`
to hide it. Desktop cards open the original Worker's workbench alongside Bot chat.
Web task cards also open the original task in the chat workbench. The workbench
shows local and remote Workers and exposes their available controls. Closing the pane leaves the task running. Never create a task merely to
view retained work.

The workbench can attach a terminal when the original local task supports it.
An unknown launch stays with its original attempt. Terminal preferences are in
Settings → General → Advanced task settings. Change them only when requested.
Routine task observation needs neither Screen Recording nor Accessibility. Use
Settings → Privacy & permissions for an actual permission problem.

Browser tools run on the configured host or selected Worker, not the viewer's
machine. Closing a browser does not stop work. Web has no terminal window;
Linux/WSL desktop computer use is unsupported.
