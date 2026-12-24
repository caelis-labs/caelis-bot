package api

import (
	"context"
	"slices"
)

// TaskProvider is the host-only application coordinator. These handles name
// Bot-owned work, never arbitrary provider conversations or UI sessions.
// The application owns allocation/reporting; native mutation receipts stay in
// WorkRuntime. A protocol adapter does not implement this product interface.
// Start and ordinary Send require an active authorized secretary request. Host-
// validated original question answers retain their own scope while Bot is idle.
// Inputs preserve their source,
// and reject conflicting request IDs. An unknown outcome is not a retry grant.
// Start creates a missing explicit workspace directory or allocates a private
// directory when no workspace is selected. It never populates a selected
// workspace; the Bot must provide any project context in its assignment.
// Stop addresses the exact active turn; read/list never adopt unrelated tasks.
type TaskProvider interface {
	ListTasks() []Task
	StartTask(context.Context, TaskStart) (Task, error)
	ReadTask(context.Context, string) (Task, error)
	SendTask(context.Context, TaskMessage) (Task, error)
	StopTask(context.Context, string) (Task, error)
}

// TaskCatalog manages the product watchlist independently of execution.
type TaskCatalog interface {
	QueryTasks(TaskQuery) (TaskPage, error)
	PinTask(string, bool) (TaskSummary, error)
}
type TaskWatchlist interface {
	LockTask(string, bool) (TaskSummary, error)
	ClearTasks() error
}
type TaskQuery struct {
	Query  string `json:"query,omitempty"`
	Status string `json:"status,omitempty"`
	Pinned *bool  `json:"pinned,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}
type TaskSummary struct {
	Machine     string `json:"machine,omitempty"`
	MachineName string `json:"machineName,omitempty"`
	Locked      bool   `json:"locked"`
	ID          string `json:"id"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	Outcome     string `json:"outcome,omitempty"`
	Pinned      bool   `json:"pinned"`
}
type TaskPage struct {
	Tasks                     []TaskSummary `json:"tasks"`
	NextCursor                string        `json:"nextCursor,omitempty"`
	Total                     int           `json:"total"`
	Running                   int           `json:"running"`
	Reserved                  int           `json:"reserved"`
	CompletedRetentionSeconds int           `json:"completedRetentionSeconds"`
}

type Task struct {
	Runtime     string                 `json:"runtime,omitempty"`
	Profile     string                 `json:"profile,omitempty"`
	Execution   *WorkExecutionSettings `json:"execution,omitempty"`
	Failure     *TaskFailure           `json:"failure,omitempty"`
	CreatedAt   string                 `json:"createdAt,omitempty"`
	MachineName string                 `json:"machineName,omitempty"`
	Machine     string                 `json:"machine,omitempty"`
	ID          string                 `json:"id"`
	Title       string                 `json:"title"`
	Workspace   string                 `json:"workspace"`
	Status      string                 `json:"status"`
	Outcome     string                 `json:"outcome,omitempty"`
	// InputPending describes only the original mutation returned by an input call.
	InputPending bool `json:"inputPending,omitempty"`
	// InputRejection carries a settled input's reason to the local caller.
	// It belongs to the original request rather than the persisted task view.
	InputRejection string `json:"-"`
	Result         string `json:"result,omitempty"`

	// ModelSelector and ModelName are presentation metadata captured from the
	// original owner's session and catalog. They never select an execution route.
	ModelSelector         string `json:"modelSelector,omitempty"`
	ModelName             string `json:"modelName,omitempty"`
	ModelEndpointOverride bool   `json:"modelEndpointOverride,omitempty"`
	// RuntimeName is the display name advertised by the original direct ACP Agent.
	RuntimeName string `json:"runtimeName,omitempty"`
	// ModelProvider is the native owner’s provider ID, used by some adapters
	// to restore execution. The built-in openai ID is shared across connection types.
	ModelProvider string `json:"modelProvider,omitempty"`

	// CanPromptWhileActive is negotiated by the original live session.
	CanPromptWhileActive bool `json:"canPromptWhileActive,omitempty"`

	// LastActivityAt and AwaitingInput are optional workbench presentation facts.
	LastActivityAt string `json:"lastActivityAt,omitempty"`
	AwaitingInput  bool   `json:"awaitingInput,omitempty"`
	// StatusCurrent is set by the workbench projection when the original owner
	// supplies current execution evidence. Retained history does not set it.
	StatusCurrent bool `json:"statusCurrent,omitempty"`
}
type TaskStart struct {
	Effort      string              `json:"effort,omitempty"`
	Profile     string              `json:"profile,omitempty"`
	Attachments []TaskFileReference `json:"attachments,omitempty"`
	Machine     string              `json:"machine,omitempty"`
	RequestID   string              `json:"requestId"`
	Title       string              `json:"title"`
	Prompt      string              `json:"prompt"`
	Workspace   string              `json:"workspace,omitempty"`
	Files       []InputFile         `json:"-"`
	FileDigests []string            `json:"fileDigests,omitempty"`
}
type TaskMessage struct {
	// A targeted follow-up must never become an idle continuation.
	SteerToken  string              `json:"steerToken,omitempty"`
	Attachments []TaskFileReference `json:"attachments,omitempty"`
	ID          string              `json:"id"`
	RequestID   string              `json:"requestId"`
	Prompt      string              `json:"prompt"`
	Files       []InputFile         `json:"-"`
	FileDigests []string            `json:"fileDigests,omitempty"`
}

// TaskReporter delivers a finite completion notification to the secretary. It
// must never replay an uncertain submission or run a model to poll idle work.
type TaskReporter interface{ DeliverTaskReport(context.Context) error }

// TaskFinisher records the Bot's explicit conclusion after inspecting a result.
// It closes temporary interactions, never stops execution or settles receipts.
type TaskFinisher interface {
	FinishTask(context.Context, string, string) (Task, error)
}

// TaskRequestReader resolves an already-owned original submission without replay.
type TaskRequestReader interface {
	ReadTaskRequest(context.Context, string) (Task, error)
}

// TaskConversationReader reads completed native Worker messages without
// acknowledging a completion notice or changing execution. A missing native
// transcript is an error, never an empty successful conversation.
type TaskConversationReader interface {
	ReadTaskConversation(context.Context, string) (TaskConversation, error)
}

type TaskConversation struct {
	Failure   *TaskFailure              `json:"failure,omitempty"`
	Rejection string                    `json:"rejection,omitempty"`
	Status    string                    `json:"status"`
	Messages  []TaskConversationMessage `json:"messages"`
	History   *WorkerHistory            `json:"history,omitempty"`
}

// WorkerHistory is the ordered presentation of persisted native items. Chat
// message IDs are shared with Messages; tool and summary IDs match observation.
type WorkerHistory struct {
	Paged        bool              `json:"paged,omitempty"`
	Before       string            `json:"before,omitempty"` // Original owner's exclusive cursor for earlier turns.
	Items        []Item            `json:"items"`
	ElapsedMS    map[string]int64  `json:"elapsedMs,omitempty"`    // Terminal turns with measured duration, by TurnKey.
	TurnStatuses map[string]string `json:"turnStatuses,omitempty"` // Terminal outcomes evidenced by the original owner, by TurnKey.
	TurnRefusals map[string]string `json:"turnRefusals,omitempty"` // Typed refusal/denial evidence per TurnKey.
}
type TaskConversationMessage struct {
	ID        string     `json:"id"`
	Role      string     `json:"role"`
	Text      string     `json:"text"`
	Artifacts []Artifact `json:"artifacts,omitempty"`
	Links     []ChatLink `json:"links,omitempty"`
}

// TaskHistoryCatalog is the model-facing, creation-time ordered view of all
// retained tasks. It is separate from the desktop watchlist catalog.
type TaskHistoryCatalog interface {
	QueryTaskHistory(TaskHistoryQuery) ([]TaskHistoryEntry, error)
}
type TaskHistoryQuery struct {
	Query, Status, CreatedAfter, CreatedBefore, Order string
	Offset, Limit                                     int
}
type TaskHistoryEntry struct {
	PendingUserApprovals int    `json:"pendingUserApprovals,omitempty"`
	ID                   string `json:"id"`
	Title                string `json:"title"`
	Status               string `json:"status"`
	CreatedAt            string `json:"createdAt,omitempty"`
	Environment          string `json:"environment"`
}

// TaskFinishToken binds inspection to the original owner/task/native generation.
// It is opaque to the model; reading a different generation invalidates it.
func TaskFinishToken(v WorkState) string {
	if v.ExecutionKey == "" || v.Activity != "idle" || v.StopPending {
		return ""
	}
	switch v.Task.Status {
	case "completed", "failed", "cancelled", "canceled", "interrupted":
	default:
		return ""
	}
	questions := []string{}
	for _, q := range v.AsyncQuestions {
		questions = append(questions, WorkFingerprint(struct {
			ID, Turn, Call string
			Questions      []AsyncQuestion
		}{q.ID, q.TurnKey, q.AsyncCallID, q.AsyncQuestions}))
	}
	slices.Sort(questions)
	return WorkFingerprint(struct {
		Runtime, Task, Machine, Execution, Status, Result string
		Questions                                         []string
	}{v.Runtime, v.Task.ID, v.Task.Machine, v.ExecutionKey, v.Task.Status, v.Task.Result, questions})
}
