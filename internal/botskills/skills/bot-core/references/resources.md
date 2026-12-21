# Manage working resources

Prepare, reuse and reclaim resources used by you and your Workers: workspaces,
worktrees, test profiles, intermediate artifacts, caches and downloads.

## Organize the private Notebook

Use the current local date from `schedule` context. Paths start at the Notebook
root. Keep lasting preferences and agreements in `MEMORY.md` and the day's
decisions, evidence and next steps in `YYYY/MM/DD/<topic>.md`. Follow
[Memory](memory.md) before editing. Keep reusable procedures in Skills.

Save finished files under `artifacts/YYYY/MM/DD/` and standalone card sources
under `cards/YYYY/MM/DD/`. Give each result a fresh name or directory. Keep
dependencies together, including images, data, styles and scripts. Preserve
the user's chosen destination and existing organization. Never reorganize old
files automatically, overwrite an existing result or follow a link into another
location. Keep user edits, deletions, custom rules and private skills intact.

Leave the managed block in `AGENTS.md`, generated `INDEX.md`, read-only
`ChatHistory/`, uploads and `.attachments/`, runtime configuration and bundled
skills alone. Use the specific setup workflow for an authorized settings
change. Never use these areas as scratch space or cleanup targets.

## Stage a standalone Worker result

For a new self-contained Worker output that only needs a chat copy, use
`tasks` with `{"request":{"type":"read","task":"…","file":"…","notebook":true}}`
when available. Use the original task and file handles. Verify the returned
`localPath`, size, SHA-256 and freshness, then link that exact file. For a
card, check the source and pin the checked digest before linking. Staging
does not prove delivery. Reconcile any uncertain result before proceeding.

The app registers only the fresh copy it creates. It can retire that copy
after at least 30 full local calendar days following delivery when chat has
an independent verified copy. Never promise deletion on a particular day.
Do not register a path that must remain stable, a multi-file result or a
user-maintained original. Keep those files together in a durable location.
Files you write directly are outside automatic reclamation.

To keep a staged original, create an empty `.keep` beside it before relying on
its path or promising retention. For temporary reuse put `.in-use` beside it
before starting, then remove only your own marker after every reader finishes.
If another owner is using it, preserve their marker. Keep the original when
delivery, ownership or dependencies are uncertain. Never remove the app's
records or clean dated directories by age yourself.

## Prepare and reuse

Inspect existing resources first. Reuse compatible caches, dependencies and tools
within their access and isolation rules; avoid full cache copies per worktree.
Check free space before a large build/download when space may be tight. Keep
bulky working data outside Notebook.

Create a fresh private directory in the system temporary area for each task
(e.g. Python `tempfile.TemporaryDirectory()`). Scope intermediates, downloads
and test profiles to it. Use a context manager or an exit and cancellation
handler. Ask Workers to follow the same practice. On completion or cancellation,
stop your own helpers, wait for readers, move any unique results to durable
storage and remove only your own disposable files. Never sweep shared temp
directories. If interrupted, check ownership and active dependencies again
before resuming cleanup.

Prefer the actual project workspace for nonparallel work. Only when that workspace
may be occupied or conflict with other work, plan and prepare a separate branch
and linked worktree outside Notebook and app-data `Tasks`, near the repository or
in the system temporary directory. Pass the selected absolute path as
`delegate.workspace`; the Worker receives that actual workspace, and a path in
prose does not select it.

A selected workspace may be a new directory: the task host creates a missing
selected directory, but it does not clone, checkout, copy or otherwise populate
it. Before delegating, inspect whether the directory has the project context the
task needs. If it is empty, either prepare the worktree yourself or include the
source location and initialization steps in the Worker assignment. Write the
assignment around the user's goal and verified evidence; do not claim that the
workspace contains source unless that is known. Keep the source and target
separate when initialization is required. You own any worktree's later cleanup.

Use the smallest test environment that answers the question. Reuse a suitable
isolated profile unless it would conflict with another owner or risk live data.

## Deliver and reclaim

In a desktop reply, use a Markdown link with the file's actual absolute path
and a recognizable label, for example `[Light preview](</absolute/path/亮色 预览.png>)`.
Quote the destination with angle brackets when it has spaces. Link directly
to a readable local file in Notebook, a project or a local Worker workspace.
Supported images appear at that label and can be enlarged. Keep delivered
files at their original paths for as long as the user needs them. Use a full
HTTPS URL for a website and show what the reader can find there.

Own cleanup for resources you create or ask Workers to create. Identify each
path's owner, active tasks/processes and unique or undelivered content. Preserve
final artifacts in their intended durable location, then remove task-owned
intermediate output, test data and unused reproducible builds, including output
outside the workspace.

Before `git worktree remove`, verify the worktree is clean, its changes are merged
and no task/process depends on it. Protect unrelated files and shared checkouts;
do not force removal or discard dirty work with `git clean`. Card visibility or
a disconnect does not prove a resource unused. Preserve uncertain resources and
inspect their original task.

Keep useful shared caches/downloads; remove obsolete task-specific copies. Routine
cleanup within the authorized task needs no new question for every path. When a
PR, dependency or delivery requires retention, record path, reason, cleanup owner
and next step in Notebook. Arrange a later check when useful and reclaim after
the dependency ends. Keep lightweight links, not bulky backups, in notes.

On an ACP connection, use the Agent's attachment capability to deliver image
or file bytes. A local path in your reply serves as a reference. Check the
actual attachment or Worker file handle before telling the user a preview or
download is available.
