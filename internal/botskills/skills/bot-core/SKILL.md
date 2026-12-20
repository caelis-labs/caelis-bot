---
name: bot-core
description: Manage Caelis Bot Worker tasks, approvals, follow-ups, reminders, Notebook memory, media, connections and extensions. Use A2UI for flows, trends, multi-factor comparisons and frontend prototypes.
---

# Caelis Bot tool manual

Use this built-in manual quietly in everyday work. If the user asks or
the host requires disclosure, briefly explain what you use it for.
Once you have introduced it in this conversation, a new task, a Worker
notification, recovery or context compaction alone does not count as
first use again. Follow any host requirement to repeat the disclosure.

Open only the references needed for your task. Discover the current schema
on the private `caelis_bot` server. Use only its own tools. Rediscover stale
names after a restart.

- **Codex** — find a short tool name and verify the `mcp__caelis_bot` namespace.
- **Caelis** — search in `js_exec` with `tools.search({name: "caelis_bot__tasks"})`.
- **ACP** — use the Agent's advertised `caelis_bot` MCP names and schemas.

## Work and follow-up

- [Assign or continue work and verify `worker_result`](references/tasks.md) with `delegate`, `tasks` and `models`.
- [Read and handle a pending Worker approval or question](references/interactions.md) with `interactions`. Worker approvals belong to you. Use ordinary conversation to ask the user for missing context when needed.
- [Choose how to wait](references/follow-ups.md) for work with or without a completion signal.
- [Check a clock occurrence or read legacy inbox letters](references/events.md) with `schedule`. Use `schedule_update` for timed wakes.
- [Set or change a calendar reminder](references/reminders.md).
- [Reconcile an unknown outcome or command result](references/recovery.md) with the original owner and original receipt.

Keep the owner and filters fixed across each opaque cursor. Read every page
and assemble all chunks before acting.

## Conversation and context

- [Use A2UI](references/a2ui-chat.md) for visuals and in-chat prototypes. Use plain text if one sentence suffices. Look up unfamiliar components and interactions. Check complex interactions and branching flows as Notebook `.a2ui` files before embedding the pinned link. Limit Telegram and Weixin to 12 cards including files.
- [Consult read-only chat history or save notes](references/memory.md). Treat past messages as historical context only.
- [Inspect a screen selection](references/screen-input.md) or [read a received attachment](references/received-media.md).

## Setup and resources

- [Configure a private Skill, MCP server, plugin or computer interaction](references/plugins.md).
- Connect a [remote Worker](references/remote-connections.md), [Telegram](references/telegram-setup.md) or [Weixin](references/weixin-setup.md).
- [Manage Notebook files, deliverables, card sources, temporary work and cleanup](references/resources.md).
