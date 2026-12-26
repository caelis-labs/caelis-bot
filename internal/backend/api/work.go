package api

import (
	"context"
	"slices"
	"strings"
)

// WorkRuntime is the native execution port consumed by the application's task
// coordinator. It owns native bindings, approvals and mutation receipts, not
// workspace allocation, product capacity or completion-report scheduling.
// All methods are host-only; the host validates the workspace and owns the role.
type WorkRuntime interface {
	WorkAdmission(context.Context) error
	WorkStates() []WorkState
	StartWork(context.Context, WorkStart) (Task, error)
	ReadWork(context.Context, string) (Task, error)
	SendWork(context.Context, TaskMessage) (Task, error)
	StopWork(context.Context, string) (Task, error)
}

// WorkConversationReader projects the original Runtime's persisted Worker
// transcript. The application checks task ownership before calling it.
type WorkConversationReader interface {
	ReadWorkConversation(context.Context, string) ([]TaskConversationMessage, error)
}

// RecordedWorkMessage permits reconciliation of a previously submitted request
// without dispatching duplicate work. Adapters still check its exact intent.
type RecordedWorkMessage interface{ WorkMessageRecorded(TaskMessage) bool }

// WorkMessageRejection proves this invocation did not accept the message, before
// dispatch or by definitive native rejection. A failed receipt lookup must not
// settle an earlier dispatch. Task status and missing receipts are not proof.
type WorkMessageRejection struct {
	Cause error
	// Code is a stable, optional local classification, never native error text.
	// Creation refusals use updater_paused, work_admission_failed,
	// workspace_invalid, source_not_authorized, native_conflict or native_rejected.
	// capacity_full with an empty task ID can prove a new start was refused
	// before a native task was allocated.
	// Preparation failures use input_preparation_failed, input_validation_failed
	// or workspace_preparation_failed; none implies a safe timed retry.
	// Empty legacy codes carry no retry guidance; Cause preserves the original error chain.
	Code string
}

func (e *WorkMessageRejection) Error() string { return e.Cause.Error() }
func (e *WorkMessageRejection) Unwrap() error { return e.Cause }

type WorkStart struct {
	TaskStart
	ID, Workspace string
	// ExecutionOverride is host-owned and applies only to a new worker.
	ExecutionOverride *WorkExecutionSettings `json:"-"`
}

// WorkRouter freezes the native backend before preparation or dispatch. An empty
// runtime resolves the current default; a nonempty runtime restores a ledger
// binding. This is a host port, never a model-selectable task parameter.
type WorkRouter interface {
	BindWork(context.Context, TaskStart, string, string) (string, error)
	OwnsWork(string) bool
}

// WorkPreparationRollback releases only a reservation that has never attempted
// Worker dispatch. It must not discard unknown execution owners.
type WorkPreparationRollback interface {
	ReleaseWorkPreparation(string) error
}

type LocalWorkerSettings struct {
	Runtime        string                 `json:"runtime"`
	Ready          bool                   `json:"ready"`
	Work           WorkExecutionSettings  `json:"work"`
	Models         []ModelOption          `json:"models"`
	RuntimeDefault *WorkExecutionSettings `json:"runtimeDefault"`
}
type LocalWorkerController interface {
	InspectLocalWorker(context.Context, string) (LocalWorkerSettings, error)
	SaveLocalWorkerModel(context.Context, WorkExecutionSettings) (LocalWorkerSettings, error)
}

// WorkActivityOwnerUnavailable means the original process is confirmed gone.
// Its saved task remains unknown and readable but cannot occupy a new owner slot.
const WorkActivityOwnerUnavailable = "owner_unavailable"

// WorkState projects authoritative execution facts. ExecutionKey is an opaque
// native generation, never a product-generated inference from assistant prose.
type WorkState struct {
	// UnboundStart is affirmative owner evidence. A missing observation or
	// an unreadable session with no current turn cannot establish this.
	UnboundStart bool `json:",omitempty"`
	// SteerToken binds a single active execution. This is independent of
	// session-wide permission to insert prompts while a Worker is busy.
	SteerToken string `json:",omitempty"`
	// Only a count crosses the task query boundary for user-only approvals.
	PendingUserApprovals int `json:",omitempty"`
	// InputReceipt identifies the original prompt independently of execution status.
	InputReceipt *WorkOperation `json:",omitempty"`
	StartReceipt *WorkOperation `json:",omitempty"`
	// InputReceipts holds additional operations on the same binding.
	// Earlier receipts settle only their own request, never this execution.
	InputReceipts []WorkOperation `json:",omitempty"`
	// LastActivityAt is Unix milliseconds from native activity or its live
	// durable receipt. An owner without time evidence leaves it zero.
	LastActivityAt int64 `json:",omitempty"`
	// TaskEnded is an explicit task-level termination fact. A completed native
	// turn or final_answer is not sufficient: asynchronous input may still be due.
	// The product Manager overlays its explicit, generation-fenced finish receipt;
	// native adapters alone leave it false and preserve bounded questions. Closure
	// applies only to AsyncQuestions in this observation, never a later question
	// admitted before a delayed finish observer reaches the controller.
	TaskEnded bool
	// TurnKey identifies the current native turn; completion of a turn that asked
	// a question is a yield, not proof that the user task no longer needs input.
	TurnKey string
	Runtime string
	Task    Task
	// AsyncQuestions are host-only completed Codex question items owned by this
	// Worker. They do not turn a Worker transcript into Bot conversation history.
	// Failure, cancellation and explicit finish close only these exact identities;
	// a late snapshot cannot close a question admitted by a later observation.
	AsyncQuestions []Item `json:"-"`
	// Activity is active, idle, owner_unavailable, or empty when the native
	// owner has not been checked in this connection generation. It is
	// independent of task outcome.
	Activity       string
	OriginalPrompt string
	ExecutionKey   string
	// LegacyExecutionKey is an adapter-proven alias of this exact generation
	// used by older persisted task catalogs. It is only for migrating receipts;
	// a previous report ID must never identify a later active execution.
	LegacyExecutionKey string `json:",omitempty"`
	// StopExecutionKey fences the complete native cancellation target, which
	// may include a handle/run in addition to the completion generation.
	StopExecutionKey string
	// StopAcknowledged comes from the exact native stop receipt for this turn.
	// It does not prove interruption; only an interrupted terminal can suppress a report.
	StopAcknowledged bool
	StopRequested    bool
	// StopPending identifies an uncertain capacity stop that still awaits the
	// original Turn's terminal fact. It must not suppress that later report.
	StopPending bool
	// StopResolution is the original native Turn's terminal status after an
	// uncertain capacity stop. Empty means no terminal fact; ordinary stops do
	// not set it. The host uses this typed fact for the completion report.
	StopResolution string
	// Existing native bindings may contain a completion receipt from before the
	// product coordinator existed. Import it once, so upgrading cannot re-report.
	PreviousReportID, PreviousReportState string
	StartFingerprint                      string
}

// CurrentSteerToken is the common live gate for display and submission.
// A cached execution identifier by itself never grants busy input.
func (s WorkState) CurrentSteerToken() string {
	if s.Activity != "active" || s.ExecutionKey == "" || s.StopRequested || s.StopPending || s.StopAcknowledged {
		return ""
	}
	// A session that also supports overlapping prompts can bind a new
	// input while the previous RPC is live. Lost receipts never qualify.
	concurrent := s.Task.CanPromptWhileActive && s.Task.Status == "running"
	if !concurrent && (s.Task.Status != "working" || s.Task.InputPending) {
		return ""
	}
	if op := s.InputReceipt; op != nil && op.Outcome == "unknown" && !(concurrent && op.Pending) {
		return ""
	}
	return s.SteerToken
}

// SortInputReceipts keeps snapshots stable across native journal map iteration.
func (s *WorkState) SortInputReceipts() {
	slices.SortFunc(s.InputReceipts, func(a, b WorkOperation) int { return strings.Compare(a.RequestID, b.RequestID) })
}

// InputReceiptList returns all input receipts carried by this observation,
// including earlier prompts sharing the current execution.
func (s WorkState) InputReceiptList() []WorkOperation {
	out := make([]WorkOperation, 0, 2+len(s.InputReceipts))
	if s.StartReceipt != nil {
		out = append(out, *s.StartReceipt)
	}
	if s.InputReceipt != nil && (s.StartReceipt == nil || *s.StartReceipt != *s.InputReceipt) {
		out = append(out, *s.InputReceipt)
	}
	out = append(out, s.InputReceipts...)
	return out
}

// WorkTerminalProvider exposes an owned native target to the host, never a shell
// command supplied by the model or renderer. Resolving does not start a turn.
type WorkTerminalProvider interface {
	WorkTerminal(context.Context, string) (TerminalTarget, error)
}
type TerminalTarget struct {
	Runtime, Binary, Endpoint, Thread, Directory, CodexHome string
	// Caelis attaches with the local user credential file; never embed its bytes.
	Session, Store, TokenFile string
}
type TaskPreview struct {
	// NoticeGeneration is host-only presentation identity. The native task
	// execution and receipt IDs never enter the renderer's JSON payload.
	NoticeGeneration string `json:"-"`
	NoticeClaimed    bool   `json:"-"`
	TargetLabel      string `json:"targetLabel,omitempty"`
	Locked           bool   `json:"locked"`
	Provider         string `json:"provider,omitempty"`
	ID               string `json:"id"`
	Prompt           string `json:"prompt"`
	Status           string `json:"status"`
}

// RemoteWorkspaceRuntime resolves a target path without evaluating it locally.
type RemoteWorkspaceRuntime interface {
	// RemoteStartFingerprint binds receipt reads to the transported intent.
	RemoteStartFingerprint(WorkStart) string
	PrepareRemoteWork(context.Context, TaskStart, string) (string, error)
}
type TaskMachine struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Runtime string `json:"runtime"`
	Ready   bool   `json:"ready"`
}
type TaskMachineProvider interface{ TaskMachines() []TaskMachine }

// WorkerInteractionPort exposes only original, Bot-owned Worker approval
// requests to the resident Bot. Native adapters still own every decision.
type WorkerInteractionPort interface {
	WorkerApprovals() []Approval
	DecideWorkerApproval(context.Context, Decision) (Approval, error)
	WorkerQuestions() []WorkerQuestion
	AnswerWorkerQuestion(context.Context, string, string, string) (Receipt, error)
}

type WorkerQuestion struct {
	Binding     string   `json:"binding"`
	OperationID string   `json:"operationId,omitempty"`
	Reason      string   `json:"reason,omitempty"`
	ExpiresAt   int64    `json:"expiresAt,omitempty"`
	ID          string   `json:"id"`
	TaskID      string   `json:"taskId"`
	TaskTitle   string   `json:"taskTitle"`
	Title       string   `json:"title"`
	Options     []string `json:"options,omitempty"`
	State       string   `json:"state,omitempty"`
}

// BackgroundGrantRevoker retires pinned native grants from older schedules.
type BackgroundGrantRevoker interface {
	RevokeBackground(context.Context, string) error
}

// QuestionClosure is a retired peer compatibility shape. Receivers acknowledge
// it without model input; question lifecycle belongs to the local host.
// Only the adapter can validate the original call and native owner.
type QuestionClosure struct {
	ID, ItemID, CallID, Owner, WorkID, State, Reason string
	Index                                            int
}
type QuestionClosureReceiver interface {
	ReceiveQuestionClosure(context.Context, QuestionClosure) error
}
type WorkerQuestionPresenter interface {
	PresentWorkerQuestion(context.Context, string, *QuestionPresentation) (Receipt, error)
}
