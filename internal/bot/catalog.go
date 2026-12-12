package bot

import (
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	tc "github.com/caelis-labs/caelis-bot/internal/toolcontract"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

func requestID() tc.Schema {
	return tc.Schema{"type": "string", "pattern": "^[A-Za-z0-9_-]{8,128}$"}
}
func text(max int) tc.Schema { return tc.Schema{"type": "string", "minLength": 1, "maxLength": max} }
func taskDefinitions() []api.ToolDefinition {
	query := tc.Schema{"query": tc.String("Search task title, original assignment or handle"), "status": tc.String("Exact status filter"), "createdAfter": tc.String("Inclusive RFC3339 timestamp with timezone"), "createdBefore": tc.String("Exclusive RFC3339 timestamp with timezone"), "offset": tc.Integer(0, 1000000), "limit": tc.Integer(1, 50), "order": tc.Enum("asc", "desc")}
	return []api.ToolDefinition{
		tc.Definition("bot_tasks", "List all retained Bot-owned tasks by creation time (newest first; follow nextOffset with unchanged filters), list connected execution environments and their Worker model profiles (model.efforts lists exact reasoning choices, model.defaultEffort reports the catalog default, an empty list offers no verified choice), read Worker messages (completed tasks default to full, otherwise preview. Follow nextCursor within a page, then nextOffset without cursor. Use messageId for one exact message), stop an exact task without deleting it, explicitly finish a confirmed idle task after verifying its result to close its remaining temporary questions, or pin an expired card for the user. The file operation returns a checked A-local copy with SHA-256 and cache freshness; read it with native file/image tools. Cached bytes are not proof of remote latest content. Reads never consume messages or continue work. Missing native history is an error. Local is the Runtime hosting this Bot; remote selection requires the user's direction.", tc.Request(
			tc.Branch("profiles", tc.Schema{"environment": text(256), "source": tc.String("Optional exact runtime source. Reads only this source and can load an undiscovered ACP catalog."), "refresh": tc.Schema{"type": "boolean", "description": "Refresh the specified source only"}, "cursor": tc.String("Opaque nextCursor for the original model profile catalog")}), tc.Branch("environments", tc.Schema{"cursor": tc.String("Opaque nextCursor for original JSON")}), tc.Branch("ssh_hosts", tc.Schema{"cursor": tc.String("Opaque nextCursor for original JSON")}), tc.Branch("list", query),
			tc.Branch("read", tc.Schema{"task": text(256), "offset": tc.Integer(0, 1000000), "limit": tc.Integer(1, workerread.MessageLimit), "messageId": text(512), "view": tc.Enum("preview", "full"), "cursor": tc.String("Opaque nextCursor for original message-page JSON; repeat task, view, and offset/limit or messageId")}, "task"),
			tc.Branch("observe", tc.Schema{"task": text(256), "cursor": tc.String("Opaque nextCursor for original observation JSON")}, "task"),
			tc.Branch("reconcile", tc.Schema{"task": text(256), "requestId": requestID()}, "task", "requestId"),
			tc.Branch("file", tc.Schema{"task": text(256), "file": text(2048)}, "task", "file"),
			tc.Branch("stop", tc.Schema{"task": text(256)}, "task"),
			tc.Branch("finish", tc.Schema{"task": text(256), "token": text(128)}, "task", "token"),
			tc.Branch("pin", tc.Schema{"task": text(256), "pinned": tc.Schema{"type": "boolean"}}, "task", "pinned"))),
		tc.Definition("bot_delegate", "Assign work on the user's behalf. Write an objective prompt with the goal, relevant context, constraints and acceptance criteria. Include style only where it applies to the deliverable. Supply task to continue or steer the original Worker. The Host derives the submission ID from the original tool invocation. Creation only: optional title, workspace, environment, profile and effort; omit environment for local. Use a profile ID returned by bot_tasks profiles for that environment, or omit profile for its default. For effort use an exact model.efforts value for that target profile. Omit effort to keep the target’s normal selection. Attachments use stable user-upload or owned Worker artifact references. Check an unconfirmed dispatch by its original receipt.", tc.Object(
			tc.Schema{"prompt": text(24000), "task": text(256), "title": text(160), "workspace": tc.String("Optional absolute existing directory for a new task"), "environment": text(256), "profile": text(2070), "effort": text(64), "attachments": tc.Schema{"type": "array", "maxItems": 8, "items": tc.Object(tc.Schema{"taskId": text(256), "id": text(2048)}, "id")}}, "prompt")),
		tc.Definition("bot_interactions", "Inspect and resolve native Worker approvals and asynchronous questions. List pages actionable pending requests; unknown delivery receipts are read separately by original ID; read an original ID for complete data, including all lossless JSON chunks before any decision. Retained requests remain readable by ID. Use exact IDs and the narrowest authorized option. Session scope requires authorization for later matching requests. Only decision_not_dispatched allows correcting a still-pending authorized request. Never resend an uncertain decision. Delivery or resolution never proves execution. Answer from known task context or present the original question to the user when unclear. Present preserves one question lifecycle and never answers it. Presentation is optional lossless layout only: its title followed by context must equal the original question and its options must exactly equal the original answers in order. Never provide paraphrases or aliases; omit presentation for long originals. Author concise questions at source. Never summarize a native permission approval. Runtime remains authoritative; never decide this Bot's own approval or retry an unknown result.", tc.Request(
			tc.Branch("list", tc.Schema{"limit": tc.Integer(1, 50), "cursor": tc.String("Opaque nextCursor; repeat unchanged")}),
			tc.Branch("read", tc.Schema{"kind": tc.Enum("approval", "question"), "id": text(256), "cursor": tc.String("Opaque nextCursor for lossless JSON chunks; repeat kind and id")}, "kind", "id"),
			tc.Branch("decide", tc.Schema{"approval": text(256), "choice": text(256), "answers": tc.Schema{"type": "object", "additionalProperties": tc.Schema{"type": "array", "items": text(16384)}}}, "approval", "choice"),
			tc.Branch("present", tc.Schema{"question": text(32), "presentation": tc.Object(tc.Schema{"title": text(80), "context": text(160), "options": tc.Schema{"type": "array", "items": text(48)}}, "title", "options")}, "question"),
			tc.Branch("answer", tc.Schema{"question": text(32), "value": text(16384), "binding": text(128), "requestId": requestID()}, "question", "binding", "value", "requestId"))),
	}
}
func calendarTrigger() tc.Schema {
	return tc.Branch("calendar", tc.Schema{
		"timeZone": text(128), "weekdays": tc.Schema{"type": "array", "maxItems": 7, "uniqueItems": true, "items": tc.Integer(1, 7)}, "windowStart": tc.String("Inclusive HH:MM"), "windowEnd": tc.String("Exclusive HH:MM, overnight allowed"),
		"schedule": tc.Schema{"anyOf": []tc.Schema{
			tc.Branch("at", tc.Schema{"at": tc.String("One-off RFC3339 timestamp with offset")}, "at"),
			tc.Branch("interval", tc.Schema{"everyMinutes": tc.Integer(1, 10080)}, "everyMinutes"),
			tc.Branch("daily", tc.Schema{"daily": tc.String("HH:MM")}, "daily"),
			tc.Branch("times", tc.Schema{"times": tc.Schema{"type": "array", "minItems": 1, "maxItems": 48, "uniqueItems": true, "items": tc.String("HH:MM")}}, "times"),
		}}}, "schedule", "timeZone")
}
func scheduleDefinitions() []api.ToolDefinition {
	updates := []tc.Schema{
		tc.Branch("save", tc.Schema{"id": tc.Schema{"type": "string", "pattern": "^[A-Za-z0-9_-]{1,64}$"}, "label": text(160), "prompt": text(4096), "trigger": calendarTrigger()}, "id", "label", "prompt", "trigger"),
		tc.Branch("callback", tc.Schema{
			"id":         tc.Schema{"type": "string", "pattern": "^[A-Za-z0-9_-]{1,64}$"},
			"label":      text(160),
			"context":    text(4096),
			"ttlSeconds": tc.Integer(30, 604800),
			"until":      tc.String("Optional RFC3339 expiry with offset (mutually exclusive with ttlSeconds; 30s to 7d)"),
		}, "id"),
		tc.Branch("remove", tc.Schema{"automation": text(256)}, "automation"),
	}
	for _, kind := range []string{"after", "at", "interval"} {
		fields := tc.Schema{
			"id": text(64), "label": text(160), "context": text(4096),
			"until": tc.String("Optional RFC3339 expiry"),
		}
		timing := "seconds"
		if kind == "at" {
			timing = "at"
			fields[timing] = text(128)
		} else {
			fields[timing] = tc.Integer(1, 31622400)
		}
		updates = append(updates, tc.Branch(kind, fields, "id", timing))
	}
	page := tc.Schema{"limit": tc.Integer(1, 50), "cursor": tc.String("Opaque nextCursor; preserve filters")}
	return []api.ToolDefinition{
		tc.Definition("bot_schedule", "Read local time, active arrangements, unread local event callback inbox, arrangement metadata, or retrieve a delivered callback body in lossless pages. read_callback marks a letter read and auto-cleans its stored body only after all pages are confirmed delivered. See bot-core events guidance.", tc.Request(
			tc.Branch("context", tc.Schema{}),
			tc.Branch("list", tc.Schema{"kind": tc.Enum("calendar", "registered", "callback"), "query": tc.String("Search label or ID"), "limit": tc.Integer(1, 50), "cursor": tc.String("Opaque nextCursor; preserve filters")}),
			tc.Branch("inbox", page),
			tc.Branch("read", tc.Schema{"handle": text(256), "cursor": tc.String("Opaque nextCursor for original JSON")}, "handle"),
			tc.Branch("read_callback", tc.Schema{"id": text(128), "cursor": tc.String("Opaque nextCursor for the next body page"), "maxBytes": tc.Integer(256, 8192)}, "id"))),
		tc.Definition("bot_schedule_update", "Arrange a timed Bot wake (after, at, interval), save a calendar reminder (save), register a one-shot local event callback (callback, minting a single-use loopback HTTP delivery URL and bearer ticket), or cancel by exact handle (remove). Stable IDs make retries idempotent; delivery tokens are disclosed only once on creation. See bot-core events guidance.", tc.Request(updates...)),
	}
}
func toolDefinitions() []api.ToolDefinition {
	out := append(taskDefinitions(), scheduleDefinitions()...)
	out = append(out, tc.Definition("bot_dream", "Clear this Bot's current context and recalled tool schemas by handing off to a fresh internal Session. Assess context redundancy naturally after delivering a batch of work or when the goal clearly changes; use this actively when many obsolete task details or unneeded tools remain. Do not wait for a context limit, and do not Dream after every turn. First save durable knowledge in MEMORY.md and Notebook files. Provide a concise handoff with identity and standing constraints, the current goal, unfinished tasks and original handles, uncertain operations and original receipts, and the next action; keep completed work to brief results. Exclude long transcripts, tool schemas, and secrets. The Runtime durably saves the handoff before starting the new Session. Bot identity, task ownership, connections, and authorization stay in force.", tc.Object(tc.Schema{"handoff": text(16384)}, "handoff")))
	return out
}
