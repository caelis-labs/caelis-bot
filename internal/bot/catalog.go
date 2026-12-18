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
		tc.Definition("tasks", "List owned tasks, read one task, or stop its active execution. Read defaults to this execution's verified final messages and files. Only continue a long result with nextCursor. Missing evidence stays unconfirmed. Use view status for waits, output for current activity, history for original messages (nextOffset), requestId alone with task for an original receipt or file alone with task for a checked local copy. Cached copies can be stale. Never replay uncertain input.", tc.Request(
			tc.Branch("ssh_hosts", tc.Schema{"cursor": tc.String("Opaque nextCursor for original JSON")}), tc.Branch("list", query),
			tc.Branch("read", tc.Schema{"task": text(256), "view": tc.Enum("result", "output"), "cursor": tc.String("Opaque nextCursor, repeat on the same task and view")}, "task"),
			tc.Branch("read", tc.Schema{"task": text(256), "view": tc.Enum("status")}, "task", "view"),
			tc.Branch("read", tc.Schema{"task": text(256), "view": tc.Enum("history", "preview"), "offset": tc.Integer(0, 1000000), "limit": tc.Integer(1, workerread.MessageLimit), "messageId": text(512), "cursor": tc.String("Opaque nextCursor for this history page")}, "task", "view"),
			tc.Branch("read", tc.Schema{"task": text(256), "requestId": requestID()}, "task", "requestId"),
			tc.Branch("read", tc.Schema{"task": text(256), "file": text(2048), "notebook": tc.Schema{"type": "boolean", "description": "Stage a standalone result for delivery in Notebook. See bot-core resources."}}, "task", "file"),
			tc.Branch("stop", tc.Schema{"task": text(256)}, "task"))),
		tc.Definition("models", "List delegatable Worker models on an environment (local by default), or list environments. sources[].delegateDefault describes omission of both profile and effort. Only resolved values are known. Optional sources[].quota shows shared 5h and weekly remaining percentages, reset times and separate Codex credits. Missing values are unknown. model.defaultEffort is the catalog default. Use the exact profile ID and model.efforts for new work. An empty effort list offers no verified choice. Refresh only one source. Remote selection requires user direction.", tc.Request(
			tc.Branch("list", tc.Schema{"environment": text(256), "source": tc.String("Optional exact runtime source. Reads only this source and can load an undiscovered ACP catalog."), "refresh": tc.Schema{"type": "boolean", "description": "Refresh the specified source only"}, "cursor": tc.String("Opaque nextCursor for the original model profile catalog")}), tc.Branch("environments", tc.Schema{"cursor": tc.String("Opaque nextCursor for original JSON")}))),
		tc.Definition("delegate", "For a new Worker, assume no prior conversation. Briefly state the user's goal, essential context and acceptance criteria. To continue or steer the original Worker, supply task and focus on changes and next steps. Specify style only if the deliverable requires it. The Host derives the submission ID from the original tool invocation. Creation only: optional title, workspace, environment, profile and effort; omit environment for local. Use a profile ID returned by the models list for that environment, or omit profile for its default. For effort use an exact model.efforts value for that target profile. Omit effort to keep the target’s normal selection. Attachments use stable user-upload or owned Worker artifact references. Check an unconfirmed dispatch by its original receipt.", tc.Object(
			tc.Schema{"prompt": text(24000), "task": text(256), "title": text(160), "workspace": tc.String("Optional absolute existing directory for a new task"), "environment": text(256), "profile": text(2070), "effort": text(64), "attachments": tc.Schema{"type": "array", "maxItems": 8, "items": tc.Object(tc.Schema{"taskId": text(256), "id": text(2048)}, "id")}}, "prompt")),
		tc.Definition("interactions", "Inspect Worker approvals, synchronous forms (decide with answers keyed by field ID) and async questions (answer with exact value). List includes userOnlyReason status entries for coordination and original card presentation only; unknown delivery receipts are read separately by original ID; read an original ID for complete data, including all lossless JSON chunks before any decision. Retained requests remain readable by ID. Use exact IDs and the narrowest authorized option. Session scope requires authorization for later matching requests. Only decision_not_dispatched allows correcting a still-pending authorized request. Never resend an uncertain decision. Delivery or resolution never proves execution. For decide or answer, use present=true alone with the original ID to show its original card and leave it pending. Later answer only within original authority. Never answer user-only requests. Never summarize a native permission approval. Runtime remains authoritative; never decide this Bot's own approval or retry an unknown result.", tc.Request(
			tc.Branch("list", tc.Schema{"limit": tc.Integer(1, 50), "cursor": tc.String("Opaque nextCursor; repeat unchanged")}),
			tc.Branch("read", tc.Schema{"kind": tc.Enum("approval", "question"), "id": text(256), "cursor": tc.String("Opaque nextCursor for lossless JSON chunks; repeat kind and id")}, "kind", "id"),
			tc.Branch("decide", tc.Schema{"approval": text(256), "choice": text(256), "answers": tc.Schema{"type": "object", "additionalProperties": tc.Schema{"type": "array", "items": text(16384)}}}, "approval", "choice"),
			tc.Branch("decide", tc.Schema{"approval": text(256), "present": tc.Schema{"type": "boolean", "const": true}}, "approval", "present"),
			tc.Branch("answer", tc.Schema{"question": text(32), "present": tc.Schema{"type": "boolean", "const": true}}, "question", "present"),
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
		tc.Definition("schedule", "Read local time, active arrangements, legacy callback inbox, arrangement metadata, or a retained letter by its letter: handle. A readOnly result leaves it unread. See bot-core events guidance.", tc.Request(
			tc.Branch("context", tc.Schema{}),
			tc.Branch("list", tc.Schema{"kind": tc.Enum("calendar", "registered", "callback"), "query": tc.String("Search label or ID"), "limit": tc.Integer(1, 50), "cursor": tc.String("Opaque nextCursor; preserve filters")}),
			tc.Branch("inbox", page),
			tc.Branch("read", tc.Schema{"handle": text(256), "cursor": tc.String("Opaque nextCursor for original JSON")}, "handle"))),
		tc.Definition("schedule_update", "Arrange a timed Bot wake (after, at, interval), save a calendar reminder (save), or cancel by exact handle (remove). Stable IDs make retries idempotent. See bot-core events guidance.", tc.Request(updates...)),
	}
}
func toolDefinitions() []api.ToolDefinition {
	return append(taskDefinitions(), scheduleDefinitions()...)
}
