package bot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

func (r *Runtime) taskPort() (api.TaskProvider, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped || r.tasks == nil {
		return nil, errors.New("task Runtime is unavailable")
	}
	return r.tasks, nil
}

func toolSubmissionID(invocation api.ToolInvocation) string {
	key := invocation.Provider + "\x00" + invocation.Session + "\x00" + invocation.Turn + "\x00" + invocation.CallID
	if invocation.CaelisMCP {
		// The stdio process namespaces its request ID, so a bridge retry
		// also has the same identity if a turn update arrives meanwhile.
		key = invocation.Provider + "\x00mcp\x00" + invocation.CallID
	}
	sum := sha256.Sum256([]byte(key))
	return "call-" + hex.EncodeToString(sum[:20])
}

func (r *Runtime) reserveDelegation(id string, args map[string]any) error {
	encoded, _ := json.Marshal(args)
	sum := sha256.Sum256(encoded)
	fingerprint := hex.EncodeToString(sum[:])
	r.mu.Lock()
	defer r.mu.Unlock()
	if old, ok := r.state.Delegations[id]; ok {
		if old.Fingerprint != fingerprint {
			return errors.New("original tool invocation already has a different task or prompt")
		}
		return nil
	}
	if r.state.Delegations == nil {
		r.state.Delegations = map[string]delegationIntent{}
	}
	r.state.Delegations[id] = delegationIntent{Fingerprint: fingerprint, Task: str(args, "task")}
	if err := r.saveLocked(); err != nil {
		delete(r.state.Delegations, id)
		return &api.WorkMessageRejection{Code: "task_persistence_failed", Cause: err}
	}
	return nil
}

func taskReceipt(task api.Task) map[string]any {
	data := map[string]any{"id": task.ID, "status": task.Status}
	if task.Title != "" {
		data["title"] = task.Title
	}
	if task.Profile != "" {
		data["profile"] = task.Profile
	}
	if task.Execution != nil {
		data["execution"] = task.Execution
	}
	if task.Outcome != "" {
		data["outcome"] = task.Outcome
	}
	return data
}

func (r *Runtime) callDelegate(ctx context.Context, q map[string]any) api.ToolResult {
	invocation, ok := api.ToolInvocationFromContext(ctx)
	if !ok || invocation.Provider != r.provider || len(invocation.CallID) > 256 {
		return compactError("invocation_unavailable", errors.New("original resident tool invocation is unavailable; no Worker submission was attempted"))
	}
	provider, err := r.taskPort()
	if err != nil {
		return compactError("runtime_unavailable", err)
	}
	taskID := str(q, "task")
	if taskID != "" {
		for _, key := range []string{"title", "workspace", "environment", "profile", "effort"} {
			if _, supplied := q[key]; supplied {
				return compactError("invalid_arguments", errors.New("title, workspace, environment, profile and effort are creation-only; this task keeps its original binding"))
			}
		}
	}
	effort := str(q, "effort")
	if _, supplied := q["effort"]; supplied && (strings.TrimSpace(effort) == "" || len(effort) > 64) {
		return compactError("invalid_arguments", errors.New("Choose an exact effort from the target profile’s model.efforts."))
	}
	environment := str(q, "environment")
	if environment == "" {
		environment = "local"
	}
	machine := ""
	if taskID == "" && environment != "local" {
		machines, ok := provider.(api.TaskMachineProvider)
		if !ok {
			return compactError("environment_unavailable", errors.New("remote execution environments are unavailable"))
		}
		found := false
		for _, target := range machines.TaskMachines() {
			if target.ID == environment {
				found = target.Ready
				break
			}
		}
		if !found {
			return compactError("environment_unavailable", errors.New("selected environment is not connected; list environments and retain the original task intent"))
		}
		machine = environment
	}
	requestID := toolSubmissionID(invocation)
	if err := r.reserveDelegation(requestID, q); err != nil {
		var rejected *api.WorkMessageRejection
		if errors.As(err, &rejected) {
			return delegationFailure(api.Task{Outcome: "rejected"}, requestID, "submission_rejected", rejected.Code, delegationRejectionGuidance(rejected.Code), api.WorkRejectionDetail(rejected.Cause))
		}
		return compactError("invocation_conflict", err)
	}
	var task api.Task
	var attachments []api.TaskFileReference
	if raw, ok := q["attachments"]; ok {
		b, _ := json.Marshal(raw)
		if json.Unmarshal(b, &attachments) != nil {
			return compactError("invalid_attachments", errors.New("invalid Worker file references"))
		}
	}
	// Byte transfer shares the original invocation, but is not constrained to
	// the small text-admission timeout. Cancellation and native reconciliation
	// remain unchanged; no second upload or write retry is introduced.
	deadline := api.WorkerAdmissionTimeout
	if len(attachments) > 0 {
		deadline = api.WorkerAttachmentTimeout
	}
	bounded, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	if taskID == "" {
		task, err = provider.StartTask(bounded, api.TaskStart{RequestID: requestID, Prompt: str(q, "prompt"), Title: str(q, "title"), Workspace: str(q, "workspace"), Machine: machine, Profile: str(q, "profile"), Effort: effort, Attachments: attachments})
	} else {
		task, err = provider.SendTask(bounded, api.TaskMessage{ID: taskID, RequestID: requestID, Prompt: str(q, "prompt"), Attachments: attachments})
	}
	data := taskReceipt(task)
	data["requestId"] = requestID
	if err == nil && task.Outcome == "sent" {
		return compactValue(map[string]any{"ok": true, "outcome": "sent", "data": data,
			"guidance": "The request was written cleanly to the Worker and is running or queued. This does not confirm the Worker has read it or completed the work. Never resend this request with a new ID. Use tasks read with the original task and requestId for late errors or its final outcome."}, false)
	}
	if task.Outcome == "unknown" && task.InputPending {
		data["outcome"] = "pending"
		return compactValue(map[string]any{"ok": true, "outcome": "pending", "data": data,
			"guidance": "The Host is observing this request. Work may already be in progress. Use tasks read with the original task and requestId for its outcome. Never redispatch it."}, false)
	}
	if err != nil || task.Status == "unknown" && task.Outcome != "accepted" || task.Outcome == "unknown" || task.Outcome == "rejected" || task.Outcome == "conflicted" {
		code, message := "unconfirmed", "The original Worker submission is not confirmed. The Host retained its original receipt and will not replay it with a new ID."
		var rejected *api.WorkMessageRejection
		reason, detail := "", ""
		if task.Outcome == "rejected" || task.Outcome == "conflicted" {
			if errors.As(err, &rejected) {
				reason = rejected.Code
				detail = api.WorkRejectionDetail(rejected.Cause)
				code, message = "submission_rejected", delegationRejectionGuidance(reason)
				if task.Outcome == "conflicted" {
					code, message = "submission_conflicted", delegationRejectionGuidance("native_conflict")
				}
			} else if err == nil {
				code, reason = "submission_rejected", task.InputRejection
				if reason == "" {
					reason = "native_rejected"
				}
				if task.Outcome == "conflicted" {
					code, reason = "submission_conflicted", "native_conflict"
				}
				message = delegationRejectionGuidance(reason)
				detail = api.WorkRejectionDetail(nil)
			}
			if code == "submission_rejected" && reason == "capacity_full" && taskID == "" && task.Status == "failed" {
				message = "The native Worker connection limit is full. Keep this rejected receipt. Start a separate request when capacity becomes available."
			}
		}
		return delegationFailure(task, requestID, code, reason, message, detail)
	}
	return compactValue(map[string]any{"ok": true, "data": data}, false)
}

func delegationFailure(task api.Task, requestID, code, reason, message, detail string) api.ToolResult {
	data := taskReceipt(task)
	data["requestId"], data["reason"], data["detail"] = requestID, reason, detail
	outcome := task.Outcome
	if code == "unconfirmed" {
		outcome = "unknown"
	}
	return compactValue(map[string]any{"ok": false, "outcome": outcome, "data": data, "error": map[string]string{"code": code, "message": message, "reason": reason, "detail": detail}}, true)
}

func delegationRejectionGuidance(reason string) string {
	switch reason {
	case "worker_catalog_unavailable":
		return "The target model list has not been loaded. Read that source to load its profiles before choosing a model."
	case "task_input_invalid", "input_preparation_failed", "input_validation_failed":
		return "The Worker was not started. Check the task prompt and file references before submitting corrected input."
	case "workspace_preparation_failed":
		return "The Worker was not started. Check that the selected environment can create or access the task workspace."
	case "task_persistence_failed", "task_state_unavailable":
		return "Worker admission could not save or read the task record. Check write access and available storage for the Bot data directory before trying again."
	case "worker_effort_unavailable":
		return "The remote Worker could not prepare the requested profile and effort. Check the target profile, connection and peer version before submitting again."
	case "worker_effort_unsupported":
		return "The target could not confirm that effort for this Worker model. Check model.efforts in models list on the same environment. Do not silently change or omit a requested effort."
	case "worker_configuration_invalid", "worker_tier_unsupported":
		return "The Worker was not started. Check the saved model and parameters in the execution environment's settings."
	case "worker_target_unavailable", "worker_admission_unavailable", "environment_unavailable":
		return "The Worker was not started. Check the selected execution environment and restore its connection."
	case "worker_model_unavailable", "profile_unavailable":
		return "That model profile is unavailable on the chosen environment. Use models list to read its catalog, then select an available profile or restore the agent on that environment."
	case "updater_paused":
		return "Worker admission is temporarily paused for an update. Retry later, after at least 30 seconds; retain the original request and task."
	case "capacity_full":
		return "Worker capacity is temporarily full. Retry later, after at least 30 seconds or when active work finishes; retain the original request and task."
	case "work_admission_failed":
		return "Worker admission failed for an unclassified reason. Inspect the original request and cause before another action; no timed retry is advised."
	case "source_not_authorized":
		return "The original Worker invocation could not be verified. Retain the task and request and inspect the original binding; waiting or changing workspace cannot repair an identity mismatch."
	case "workspace_invalid":
		return "The workspace was rejected before Worker input was accepted. Use an existing project directory outside the Bot private Notebook, or omit workspace for an isolated task directory."
	case "workspace_unavailable":
		return api.ErrTaskWorkspaceUnavailable.Error()
	case "native_conflict":
		return "The original Worker submission conflicted with its native owner. Inspect the original task and request before another action."
	case "worker_auth_required":
		return "Sign in to the original Worker agent on its execution environment before sending again."
	case "owner_unavailable":
		return "The original Worker session is unavailable. Open its task to review the last known state and recover the original connection."
	case "worker_send_cancelled":
		return "The original Worker did not insert this request before cancellation. Review the task before sending again."
	case "native_rejected":
		return "The native owner rejected this Worker submission. Inspect the original task and refusal before another action; do not bypass a denied approval."
	default:
		return "This Worker input was rejected. Inspect the original task and refusal before another action; no retry guidance is available."
	}
}

func resultRejectionGuidance(reason string) string {
	switch reason {
	case "approval_denied":
		return "No verified final reply for this execution; an approval review denied a requested action. Use view history for original messages or status for pending work; do not bypass a denied approval."
	case "action_declined":
		return "No verified final reply for this execution; a requested action was declined. Use view history for original messages or status for pending work; do not bypass a declined action."
	default:
		return delegationRejectionGuidance(reason)
	}
}

func resultFailureRefusalGuidance(failure *api.TaskFailure) string {
	if failure == nil {
		return ""
	}
	switch failure.Code {
	case "refusal":
		return "No verified deliverable because the model refused this execution. Inspect failure or view history before taking another action."
	case "tooManyDenials", "cyberPolicy", "misalignmentPolicyViolation":
		return "No verified deliverable because native policy did not permit this execution. Inspect failure or view history before taking another action; do not bypass a policy refusal or denied approval."
	default:
		return ""
	}
}

func taskEnvironments(provider api.TaskProvider, localStatus string) []map[string]string {
	if localStatus == "ready" {
		localStatus = "connected"
	}
	if localStatus == "" {
		localStatus = "unavailable"
	}
	out := []map[string]string{{"key": "local", "name": "This machine", "status": localStatus}}
	if machines, ok := provider.(api.TaskMachineProvider); ok {
		for _, target := range machines.TaskMachines() {
			if target.ID == "" || target.ID == "local" {
				continue
			}
			status := "unavailable"
			if target.Ready {
				status = "connected"
			}
			out = append(out, map[string]string{"key": target.ID, "name": target.Name, "status": status})
		}
	}
	sort.Slice(out[1:], func(i, j int) bool { return out[i+1]["key"] < out[j+1]["key"] })
	return out
}

func collapsedTaskText(value string) string {
	if len(value) <= 1000 {
		return value
	}
	front := 700
	for front > 0 && !utf8.RuneStart(value[front]) {
		front--
	}
	back := len(value) - 300
	for back < len(value) && !utf8.RuneStart(value[back]) {
		back++
	}
	if back <= front {
		return value
	}
	return value[:front] + fmt.Sprintf("[已折叠 %d bytes]", back-front) + value[back:]
}

const taskTransportBudget = 7 << 20

func fullTaskValue(value map[string]any, q map[string]any) api.ToolResult {
	return boundedTaskValue(value, q, "")
}

func boundedTaskValue(value, q map[string]any, execution string) api.ToolResult {
	size := len(encoded(value))
	if size > taskTransportBudget {
		return taskMessageTooLarge()
	}
	if size <= 12<<10 && str(q, "cursor") == "" {
		return compactValue(value, false)
	}
	return taskChunks(value, q, execution)
}

func taskMessageTooLarge() api.ToolResult {
	return compactError("message_too_large", errors.New("original native message exceeds the bounded tool transport; open the task in its native client"))
}

func (r *Runtime) callModels(ctx context.Context, q map[string]any) api.ToolResult {
	provider, err := r.taskPort()
	if err != nil {
		return compactError("runtime_unavailable", err)
	}
	bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	switch str(q, "type") {
	case "environments":
		return boundedData(map[string]any{"ok": true, "data": taskEnvironments(provider, r.engine.Snapshot().Connection)}, q)
	case "list":
		machine := str(q, "environment")
		if machine == "local" {
			machine = ""
		}
		source := str(q, "source")
		refresh, _ := q["refresh"].(bool)
		if refresh && source == "" {
			return compactError("invalid_arguments", errors.New("Choose one source to refresh."))
		}
		query := api.ModelProfileQuery{Source: source, Refresh: refresh && str(q, "cursor") == ""}
		var listing api.ModelProfileListing
		var err error
		if p, ok := provider.(api.WorkerModelProfileQuery); ok {
			listing, err = p.QueryWorkerModelProfiles(bounded, machine, query)
		} else if p, ok := provider.(api.WorkerModelProfileCatalog); ok && query == (api.ModelProfileQuery{}) {
			listing.Profiles, err = p.WorkerModelProfiles(bounded, machine)
		} else {
			return compactError("unavailable", errors.New("Worker model profile query is unavailable"))
		}
		if errors.Is(err, api.ErrScopedModelProfilesUnsupported) {
			return compactError("profile_query_unsupported", errors.New("Update the target Bot to query its model catalog by source."))
		}
		if err != nil {
			return compactError("profile_unavailable", errors.New("The target model profile catalog is unavailable. Check the source, connection and version."))
		}
		result := map[string]any{"ok": true, "data": listing.Profiles}
		if len(listing.Sources) > 0 {
			sources := slices.Clone(listing.Sources)
			now := time.Now()
			for i, source := range sources {
				sources[i].Quota = source.Quota.SummaryFor(source.Source, now)
			}
			result["sources"] = sources
		}
		return boundedData(result, q)
	}
	return compactError("invalid_arguments", errors.New("Unknown model query"))
}

func (r *Runtime) callTasksV3(ctx context.Context, q map[string]any) api.ToolResult {
	provider, err := r.taskPort()
	if err != nil {
		return compactError("runtime_unavailable", err)
	}
	bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	op := str(q, "type")
	if op == "read" {
		switch {
		case str(q, "requestId") != "":
			op = "receipt"
		case str(q, "file") != "":
			op = "file"
		case str(q, "view") == "status" || str(q, "view") == "output":
			op = "observation"
		}
	}
	switch op {
	case "ssh_hosts":
		p, ok := provider.(interface{ SSHHosts() (api.SSHHosts, error) })
		if !ok {
			return compactError("unavailable", errors.New("SSH hosts unavailable"))
		}
		v, e := p.SSHHosts()
		if e != nil {
			return compactError("unavailable", e)
		}
		return boundedData(map[string]any{"ok": true, "data": v}, q)
	case "list":
		catalog, ok := provider.(api.TaskHistoryCatalog)
		if !ok {
			return compactError("unavailable", errors.New("task history catalog unavailable"))
		}
		query := api.TaskHistoryQuery{Query: str(q, "query"), Status: str(q, "status"), CreatedAfter: str(q, "createdAfter"), CreatedBefore: str(q, "createdBefore"), Order: str(q, "order")}
		if value, ok := q["offset"].(float64); ok {
			query.Offset = int(value)
		}
		if value, ok := q["limit"].(float64); ok {
			query.Limit = int(value)
		}
		page, err := catalog.QueryTaskHistory(query)
		if err != nil {
			return compactError("invalid_or_unavailable_query", err)
		}
		end := 0
		for end < len(page) {
			if end > 0 && len(encoded(page[:end+1])) > 16<<10 {
				break
			}
			end++
		}
		data := map[string]any{"tasks": page[:end]}
		limit := query.Limit
		if limit == 0 {
			limit = 20
		}
		if end < len(page) || len(page) == limit {
			data["nextOffset"] = query.Offset + end
		}
		return compactValue(map[string]any{"ok": true, "data": data}, false)
	case "read":
		reader, ok := provider.(api.TaskConversationReader)
		if !ok {
			return compactError("unavailable", errors.New("native Worker message reading unavailable"))
		}
		view := str(q, "view")
		if view == "" || view == "result" {
			return r.readResult(bounded, reader, q)
		}
		partial := view == "preview" || str(q, "messageId") != ""
		if _, detail := q["messageId"]; detail {
			if _, paged := q["offset"]; paged {
				return compactError("invalid_arguments", errors.New("messageId cannot be combined with offset or limit"))
			}
			if _, paged := q["limit"]; paged {
				return compactError("invalid_arguments", errors.New("messageId cannot be combined with offset or limit"))
			}
		}

		read := &workerread.Scope{Partial: partial}
		conversation, err := reader.ReadTaskConversation(workerread.WithScope(bounded, read), str(q, "task"))
		if err != nil {
			return historyReadError(err, errors.New("original Worker messages could not be read; retry this same task after the Runtime reconnects"))
		}
		if id := str(q, "messageId"); id != "" {
			for _, message := range conversation.Messages {
				if message.ID == id {
					data := map[string]any{"status": conversation.Status, "message": message}
					return r.workerResultValue(bounded, str(q, "task"), read, []api.TaskConversationMessage{message}, fullTaskValue(taskReadPayload(data, conversation.Failure), q))
				}
			}
			return compactError("message_not_found", errors.New("messageId is not a completed User or Assistant message in this task"))
		}
		offset, limit := 0, 10
		if value, ok := q["offset"].(float64); ok {
			offset = int(value)
		}
		if value, ok := q["limit"].(float64); ok {
			limit = int(value)
		}
		messages := []api.TaskConversationMessage{}
		if offset < len(conversation.Messages) {
			messages = append(messages, conversation.Messages[offset:min(len(conversation.Messages), offset+limit)]...)
		}
		if view == "history" {
			page, out := fullTaskPage(conversation, messages, offset, q, read.ResultFingerprint)
			out = r.workerResultValue(bounded, str(q, "task"), read, page, out)
			return r.taskReportValue(bounded, str(q, "task"), read, offset, len(page), len(conversation.Messages), out)
		}
		for i := range messages {
			messages[i].Text = collapsedTaskText(messages[i].Text)
		}
		data := map[string]any{"status": conversation.Status, "messages": messages}
		out := fullTaskValue(taskReadPayload(data, conversation.Failure), q)
		return r.workerResultValue(bounded, str(q, "task"), read, messages, out)
	case "observation":
		p, ok := provider.(api.TaskObserver)
		if !ok {
			return compactError("unavailable", errors.New("Worker observation unavailable"))
		}
		v, err := p.ObserveTask(bounded, str(q, "task"))
		if errors.Is(err, api.ErrWorkObservationChanged) {
			return compactError("observation_changed", errors.New("Worker state advanced during observation. Read the same task again"))
		}
		if err != nil {
			return compactError("original_owner_unavailable", err)
		}
		data := map[string]any{}
		if v.State.Task.StatusCurrent && v.State.PendingUserApprovals > 0 {
			data["pendingUserApprovals"] = v.State.PendingUserApprovals
		}
		value := taskReadPayload(data, v.State.Task.Failure)
		if str(q, "view") == "status" {
			r.taskStatus(data, v)
			return compactValue(value, false)
		}
		value["nativeRevision"] = v.Revision
		data["task"], data["items"] = v.State.Task, v.Items
		data["revision"] = interactionFingerprint(data)
		return boundedTaskValue(value, q, v.State.ExecutionKey)
	case "receipt":
		p, ok := provider.(api.TaskOperationReader)
		if !ok {
			return compactError("unavailable", api.ErrWorkOperationUnsupported)
		}
		v, err := p.ReconcileTaskRequest(bounded, str(q, "task"), str(q, "requestId"))
		if err != nil {
			return compactError("original_operation_unavailable", err)
		}
		value := map[string]any{"ok": true, "data": v}
		if v.Pending && (v.Kind == "start" || v.Kind == "send") && v.Outcome == "unknown" {
			value["outcome"] = "pending"
			value["guidance"] = "The Host is observing the original request. Work may already be in progress. Check task status separately and never resend this request."
		} else if v.Outcome == "sent" && (v.Kind == "start" || v.Kind == "send") {
			value["outcome"] = "sent"
			value["guidance"] = "The original request was written cleanly to the Worker and is still running or queued. This does not confirm the Worker has read it or completed the work. Never resend this request."
		} else if v.Outcome == "rejected" && v.Rejection != "" {
			value["outcome"] = "rejected"
			value["guidance"] = delegationRejectionGuidance(v.Rejection)
		}
		return compactValue(value, false)
	case "file":
		if p, ok := provider.(api.TaskFileMaterializer); ok {
			v, err := p.MaterializeTaskFile(bounded, str(q, "task"), str(q, "file"), true)
			if err != nil {
				return compactError("native_file_unavailable", err)
			}
			if stage, _ := q["notebook"].(bool); stage {
				inv, ok := api.ToolInvocationFromContext(ctx)
				vault := r.notebook.Load()
				if !ok || inv.Provider != r.provider || vault == nil {
					return compactError("unavailable", errors.New("Notebook delivery unavailable"))
				}
				path, err := vault.StageWorkerFile(toolSubmissionID(inv), v, r.now())
				if err != nil {
					return compactError("unavailable", errors.New("Check the original Notebook delivery before continuing"))
				}
				return compactValue(map[string]any{"ok": true, "data": map[string]any{"localPath": path, "sha256": v.SHA256, "bytes": v.Bytes, "cached": v.Cached, "fetchedAt": v.FetchedAt}}, false)
			}
			return compactValue(map[string]any{"ok": true, "data": map[string]any{"artifact": api.Artifact{ID: v.ID, Name: v.Name}, "localPath": v.Path, "sha256": v.SHA256, "bytes": v.Bytes, "mediaType": v.MediaType, "cached": v.Cached, "fetchedAt": v.FetchedAt, "usage": "Read this checked A-local copy with native file/image tools. Cached bytes are the last retrieved version, not proof of the remote latest content."}}, false)
		}
		if stage, _ := q["notebook"].(bool); stage {
			return compactError("unavailable", errors.New("Notebook delivery unavailable"))
		}
		p, ok := provider.(api.TaskFileReader)
		if !ok {
			return compactError("unavailable", errors.New("Worker files unavailable"))
		}
		id, ref := str(q, "task"), str(q, "file")
		v, err := p.ReadTaskFile(bounded, id, ref)
		if err != nil {
			return compactError("native_file_unavailable", err)
		}
		if native, ok := api.ParseTaskArtifactID(ref); ok {
			ref = native.ID
		}
		return compactValue(map[string]any{"ok": true, "data": map[string]any{"artifact": api.Artifact{ID: api.TaskArtifactID(id, ref), Name: v.Name}, "bytes": len(v.Data)}}, false)
	case "stop":
		owner, ok := provider.(interface {
			api.TaskObserver
			StopTaskAt(context.Context, string, string) (api.Task, error)
		})
		if !ok {
			return compactError("unavailable", errors.New("Guarded Worker stop unavailable"))
		}
		id := str(q, "task")
		v, err := owner.ObserveTask(bounded, id)
		token := api.WorkerStopToken(v.State)
		if err != nil || v.State.Task.ID != id || !v.State.Task.StatusCurrent || token == "" {
			return compactError("original_execution_unavailable", errors.New("No confirmed active execution for this task"))
		}
		if invocation, ok := api.ToolInvocationFromContext(ctx); ok {
			// A transport retry of this call must never stop a later turn.
			if err := r.reserveDelegation(toolSubmissionID(invocation), map[string]any{"task": id, "stop": token}); err != nil {
				return compactError("original_execution_unavailable", errors.New("The original stop target could not be confirmed"))
			}
		}
		task, err := owner.StopTaskAt(bounded, id, token)
		if err != nil {
			return compactError("native_stop_unconfirmed", errors.New("original task stop is not confirmed; read the task before another action"))
		}
		if task.Outcome == "unknown" {
			return compactValue(map[string]any{"ok": true, "data": taskReceipt(task),
				"guidance": "Stop requested. Check the original task status before reporting it stopped or starting replacement work."}, false)
		}
		return compactValue(map[string]any{"ok": true, "data": taskReceipt(task)}, false)

	}
	return compactError("invalid_arguments", errors.New("unsupported task operation"))
}

func historyReadError(err, fallback error) api.ToolResult {
	if errors.Is(err, workerread.ErrTurnTooLarge) {
		return compactError("native_history_too_large", errors.New("One Worker turn exceeds the read limit. Keep the result unverified. Check available artifacts without resubmitting the task."))
	}
	return compactError("native_history_unreadable", fallback)
}

func (r *Runtime) readResult(ctx context.Context, reader api.TaskConversationReader, q map[string]any) api.ToolResult {
	task := str(q, "task")
	read := &workerread.Scope{ResultOnly: true}
	c, err := reader.ReadTaskConversation(workerread.WithScope(ctx, read), task)
	if err != nil {
		return historyReadError(err, errors.New("The original result is unavailable. Check the same task's history after reconnecting. Do not resubmit."))
	}
	data := map[string]any{"status": c.Status, "view": "result"}
	value := taskReadPayload(data, c.Failure)
	if c.Status != "completed" || read.ResultFingerprint == "" || len(c.Messages) == 0 {
		if str(q, "cursor") != "" {
			return compactError("cursor_invalid", errors.New("This result is no longer confirmed. Restart the original read."))
		}
		data["verified"] = false
		if c.Rejection != "" {
			data["rejection"] = c.Rejection
			data["guidance"] = resultRejectionGuidance(c.Rejection)
		} else if guidance := resultFailureRefusalGuidance(c.Failure); guidance != "" {
			data["guidance"] = guidance
		} else {
			data["guidance"] = "No verified deliverable for this execution. Use view history for original messages or status for pending work."
		}
		return compactValue(value, false)
	}
	data["verified"], data["messages"] = true, c.Messages
	var out api.ToolResult
	if str(q, "cursor") == "" && len(encoded(value)) <= modelOutputBudget {
		out = compactValue(value, false)
	} else {
		out = taskChunks(value, q, read.ResultFingerprint)
	}
	out = r.workerResultValue(ctx, task, read, c.Messages, out)
	return r.taskReportValue(ctx, task, read, 0, len(c.Messages), len(c.Messages), out)
}

func (r *Runtime) taskStatus(data map[string]any, v api.WorkObservation) {
	pending, unconfirmed := 0, 0
	for _, approval := range v.Approvals {
		if approval.Status == "pending" && !approval.HistoryOnly {
			pending++
		} else if !approval.Terminal() {
			unconfirmed++
		}
	}
	task := v.State.Task
	data["view"] = "status"
	data["task"] = map[string]any{
		"id": task.ID, "machine": task.Machine, "status": task.Status, "outcome": task.Outcome,
		"statusCurrent": task.StatusCurrent,
	}
	data["activity"], data["stopPending"] = v.State.Activity, v.State.StopPending
	if task.CanPromptWhileActive {
		data["canPromptWhileActive"] = true
	}
	data["pendingApprovals"], data["unconfirmedApprovals"] = pending, unconfirmed
	data["asyncQuestionItems"] = len(v.State.AsyncQuestions)
	// A retained native question item can contain several fields, some already
	// answered. Only the interaction controller knows their individual states.
	r.mu.Lock()
	port, ok := r.interactions.(interface {
		WorkerQuestionCounts(api.WorkState) (pending, unconfirmed int, complete bool)
	})
	r.mu.Unlock()
	if ok {
		if questions, answers, complete := port.WorkerQuestionCounts(v.State); complete {
			data["pendingQuestions"], data["unconfirmedAnswers"] = questions, answers
		}
	}
}

// Keep a short failure accessible even when large original messages are chunked.
// The chunked JSON retains the same fact as metadata, never an invented message.
func taskReadPayload(data map[string]any, failure *api.TaskFailure) map[string]any {
	value := map[string]any{"ok": true, "data": data}
	if failure != nil {
		data["failure"] = failure
		value["failure"] = failure
	}
	return value
}

// Return the exact prefix used for both the cursor and the delivery proof.
// JSON escaping can push a page of individually readable messages over budget.
func fullTaskPage(c api.TaskConversation, page []api.TaskConversationMessage, offset int, q map[string]any, fingerprint string) ([]api.TaskConversationMessage, api.ToolResult) {
	data := map[string]any{"status": c.Status, "messages": page}
	if offset+len(page) < len(c.Messages) {
		data["nextOffset"] = offset + len(page)
	}
	value := taskReadPayload(data, c.Failure)
	size := len(encoded(value))
	if size > taskTransportBudget && len(page) > 1 {
		// Subtract each removed row and its comma. Recompute just the
		// envelope so nextOffset and failure metadata count toward the limit.
		data["messages"] = page[:0]
		rows := size - len(encoded(value))
		for size > taskTransportBudget && len(page) > 1 {
			rows -= len(encoded(page[len(page)-1])) + 1
			page = page[:len(page)-1]
			data["nextOffset"] = offset + len(page)
			size = rows + len(encoded(value))
		}
		data["messages"] = page
	}
	if size > taskTransportBudget {
		return page, taskMessageTooLarge()
	}
	if str(q, "cursor") == "" && (size <= 12<<10 || c.Status == "completed" && size <= modelOutputBudget) {
		return page, compactValue(value, false)
	}
	return page, taskChunks(value, q, fingerprint)
}
