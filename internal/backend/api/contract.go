// Package api is the Go authority for the host-to-renderer product projection.
// Native protocol payloads and paths used to dispatch work never come from the UI.
package api

import (
	"context"
	"os"
	"slices"
)

// SilentReminder is the exact final response for a skipped scheduled activation.
const SilentReminder = "[[CAELIS_REMINDER_SKIP]]"

// WithoutWorkerApprovals keeps native Worker requests on the Bot interaction
// port. Apply this after combining active and retained owners. Resident and
// unclassified decisions keep their original user path.
func (s Snapshot) WithoutWorkerApprovals() Snapshot {
	worker := func(card Approval) bool { return card.Owner == "task" }
	if slices.ContainsFunc(s.Approvals, worker) {
		s.Approvals = slices.DeleteFunc(slices.Clone(s.Approvals), worker)
	}
	return s
}

type Snapshot struct {
	PredictionKey string `json:"predictionKey,omitempty"`
	// ProcessEpoch is an opaque Runtime-binding fence for snapshot revisions.
	ProcessEpoch string `json:"processEpoch,omitempty"`
	// Maintenance is presentation-only, derived from a confirmed native Dream
	// turn. Empty during submission uncertainty, interruption and after completion.
	Maintenance string `json:"maintenance,omitempty"`
	Scheduled   bool   `json:"scheduled"`
	Quiet       bool   `json:"quiet"`
	BotStatus   string `json:"botStatus"`
	HasEarlier  bool   `json:"hasEarlier"`
	CurrentTurn string `json:"currentTurn"`
	// RuntimeOwner is a host-only fence for replies to completed async items.
	RuntimeOwner string `json:"-"`
	// ChatOwner identifies the durable Session independently of a live connection.
	ChatOwner string `json:"-"`
	// InputSources is adapter-owned native request/turn/scope evidence. Neither
	// retained adapter history nor local chat may infer it from RuntimeOwner.
	InputSources []InputSource `json:"-"`
	// ScheduledSources links a native scheduled turn to the trusted input(s) that
	// registered its arrangement. Never inferred from prose or current channel.
	ScheduledSources []ScheduledSource `json:"-"`
	// ReportSources carries native receipt provenance independently of hidden
	// hostNotice items. It is private routing metadata, never renderer input.
	ReportSources []ReportSource `json:"-"`
	// ChatLinkRepairs carry recovered Markdown for existing local messages.
	ChatLinkRepairs  []Item `json:"-"`
	PreviewKey       string `json:"previewKey"`
	PreviewDismissed bool   `json:"previewDismissed"`
	Revision         uint64 `json:"revision"`
	Connection       string `json:"connection"`
	ConnectionIssue  string `json:"connectionIssue"`
	// RecoveryNoticeKey is an original-request keyed host notification edge. It
	// carries no authority and is never a Runtime retry instruction.
	RecoveryNoticeKey    string          `json:"recoveryNoticeKey,omitempty"`
	Phase                string          `json:"phase"`
	Message              string          `json:"message"`
	Activity             *Activity       `json:"activity"`
	CanSend              bool            `json:"canSend"`
	CanSteer             bool            `json:"canSteer"`
	CanInterrupt         bool            `json:"canInterrupt"`
	Items                []Item          `json:"items"`
	Approvals            []Approval      `json:"approvals"`
	InteractionQuestions *[]QuestionCard `json:"interactionQuestions,omitempty"`
	Reviews              []Review        `json:"reviews"`
	References           []Reference     `json:"references"`
	LoginPending         bool            `json:"loginPending"`
	LastReceipt          Receipt         `json:"lastReceipt"`
	// QuotedReceipt belongs to a composer submission routed to its quoted conversation.
	QuotedReceipt *Receipt `json:"quotedReceipt,omitempty"`
	// An empty WorkerStatuses map withdraws the last live statuses in chat.
	WorkerStatuses map[string]string `json:"workerStatuses,omitzero"`
}

type ReportSource struct {
	RuntimeOwner string
	TurnKey      string
	ReportID     string
	Phase        string
}

type ScheduledSource struct {
	RuntimeOwner, TurnKey, RequestID, Phase string
}

type InputSource struct {
	ChatOwner    string `json:",omitempty"` // durable native conversation for this source
	RuntimeOwner string
	TurnKey      string
	RequestID    string
}

type ChatUpdate struct {
	Changed  bool     `json:"changed"`
	Snapshot Snapshot `json:"snapshot"`
}
type AttachmentStorage struct {
	Files         int    `json:"files"`
	Bytes         int64  `json:"bytes"`
	EligibleFiles int    `json:"eligibleFiles"`
	EligibleBytes int64  `json:"eligibleBytes"`
	CanClean      bool   `json:"canClean"`
	Notice        string `json:"notice"`
}

// Review is a native automatic-review fact, never an actionable approval.
type Review struct {
	ID        string `json:"id"`
	TurnKey   string `json:"turnKey"`
	Owner     string `json:"owner,omitempty"`
	TaskTitle string `json:"taskTitle,omitempty"`
	Status    string `json:"status"`
	Action    string `json:"action"`
	Rationale string `json:"rationale"`
}
type Item struct {
	// Only an adapter's structured location can nominate a local Worker read.
	// It is never an artifact, a peer-supplied path or a renderer argument.
	WorkerReadLocation string `json:"-"`
	// ChatOwner is opaque provenance from the native adapter. Only the host's
	// ChatHistoryOnly marks recovered native output without publishable freshness.
	ChatHistoryOnly bool `json:"-"`
	// persisted transcript can authoritatively resolve it for a chat action.
	ChatOwner string `json:"-"`
	// HistoryID joins Worker live output to its original native transcript.
	// It is a presentation key, not a request/decision or execution target.
	HistoryID string `json:"historyId,omitempty"`
	// WorkerPhase is a provider-proven presentation phase for assistant text.
	WorkerPhase string `json:"workerPhase,omitempty"`
	// RequestID correlates a local submission with an authoritative native input.
	RequestID string `json:"requestId"`
	// SeenAt is local presentation order in Unix microseconds, not Runtime authority.
	SeenAt     int64               `json:"seenAt,omitempty"`
	TurnKey    string              `json:"turnKey"`
	ID         string              `json:"id"`
	Kind       string              `json:"kind"`
	Text       string              `json:"text"`
	Status     string              `json:"status"`
	Details    string              `json:"details"`
	Activity   *Activity           `json:"activity"`
	WorkerTool *WorkerTool         `json:"workerTool,omitempty"`
	Artifacts  []Artifact          `json:"artifacts"`
	Screen     *ScreenPresentation `json:"screen,omitempty"`
	Media      *MediaPresentation  `json:"media,omitempty"`
	Links      []ChatLink          `json:"links,omitempty"`
	// ChatText preserves Markdown for the desktop. Text retains the existing
	// text channel projection of local links and their separate file handles.
	ChatText string `json:"chatText,omitempty"`
	// InteractionAfter anchors a Worker transcript notice to an original message.
	InteractionAfter string `json:"interactionAfter,omitempty"`
	// BeforeItem places a recovered result at its original reply boundary.
	BeforeItem  string           `json:"beforeItem,omitempty"`
	ImageOutput *ChatImageSource `json:"-"`
	// Quoted is a bounded, presentation-only copy of the user's quoted context.
	// It is never used to resolve a control request.
	Quoted *QuotedMessage    `json:"quoted,omitempty"`
	Task   *TaskPresentation `json:"task,omitempty"`
	// QuestionCards are safe display handles for an already registered async
	// question. Native call IDs and model envelopes remain host-only.
	QuestionCards []QuestionCard `json:"questionCards,omitempty"`
	// QuestionReply is a receipt-backed display copy, never a decision target.
	QuestionReply *QuestionReply `json:"questionReply,omitempty"`
	// RemoteCommand marks the original remote input, before captions or private
	// answers are substituted for display. Nil also covers pre-upgrade history.
	RemoteCommand *bool `json:"remoteCommand,omitempty"`
	// Native async call metadata is host-only. QuestionCards carry only the
	// presentation-safe short references registered by the shared controller.
	AsyncCallID    string          `json:"-"`
	AsyncExpiresAt int64           `json:"-"` // Fixed original Worker question deadline, host-only.
	AsyncQuestions []AsyncQuestion `json:"-"`
}

// TaskPresentation is a visible start receipt, not a Worker transcript.
type TaskPresentation struct {
	ID     string `json:"id,omitempty"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

// QuestionPresentation only partitions original text into a title and context.
// Options must exactly equal the original native answers; aliases are rejected.
type QuestionPresentation struct {
	Title   string   `json:"title"`
	Context string   `json:"context,omitempty"`
	Options []string `json:"options"`
}

type QuestionCard struct {
	WorkerSource    bool     `json:"workerSource,omitempty"`
	ReceiptKey      string   `json:"receiptKey,omitempty"`  // presentation identity of this answer attempt
	AnswerScope     string   `json:"answerScope,omitempty"` // instance prefix for a new card answer request ID
	RejectedReplyID string   `json:"rejectedReplyId,omitempty"`
	Context         string   `json:"context,omitempty"`
	TaskTitle       string   `json:"taskTitle,omitempty"`
	ExpiresAt       int64    `json:"expiresAt,omitempty"`
	Reason          string   `json:"reason,omitempty"`
	ShortID         string   `json:"shortId"`
	Binding         string   `json:"binding"`
	Title           string   `json:"title"`
	Options         []string `json:"options"`
	State           string   `json:"state"`
}

// InInteractionQueue reports whether the original question is still live or has
// a recent delivery receipt to check. A send in progress keeps its place.
func (q QuestionCard) InInteractionQueue(now int64) bool {
	switch q.State {
	case "dispatching":
		return true
	case "", "unknown":
		return q.Reason != "deadline" && (q.ExpiresAt == 0 || q.ExpiresAt > now)
	default:
		return false
	}
}

type QuestionReply struct {
	ShortID string `json:"shortId"`
	Binding string `json:"binding"`
	Title   string `json:"title"`
	Answer  string `json:"answer"`
	Outcome string `json:"outcome"` // sending, accepted, rejected, unknown
}

type AsyncQuestion struct {
	Title   string
	Options []string
}

// MediaPresentation describes App-owned images retained for a chat item.
// IDs are opaque byte handles; paths and model inputs never enter the renderer.
type MediaPresentation struct {
	Images          []MediaImage `json:"images"`
	Caption         string       `json:"caption,omitempty"`
	AttachmentOrder []string     `json:"attachmentOrder,omitempty"`
	InputIndices    []int        `json:"-"`
}

// ChatLink describes a Markdown destination already present in the message.
// An opaque file or media handle is the only authority used to open it.
type ChatLink struct {
	Destination string           `json:"destination"`
	File        Artifact         `json:"file"`
	Image       *MediaImage      `json:"image,omitempty"`
	Source      *ChatImageSource `json:"-"`
}

// ChatImageSource is an adapter-validated file opener for host-side retention.
type ChatImageSource struct {
	Name string
	Open func() (*os.File, error)
}

type MediaImage struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	Unavailable bool   `json:"unavailable,omitempty"`
}

// ScreenPresentation is host-owned display metadata, never delivery evidence.
type ScreenPresentation struct {
	Application string        `json:"application"`
	Images      []ScreenImage `json:"images"`
}
type ScreenImage struct {
	ID     string `json:"id"`
	Role   string `json:"role"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// Activity is presentation-only metadata from a native tool's typed semantics.
// Target is a short file/tool name, never command arguments or output.
type Activity struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
}

func (i Item) HasToolResult() bool {
	return i.Kind == "tool" && (i.Status == "completed" || i.Status == "accepted") &&
		(len(i.Artifacts) > 0 || i.Media != nil && len(i.Media.Images) > 0)
}

// MaxA2UISourceBytes is the chat card source budget, including inline media.
const MaxA2UISourceBytes = 256 << 10

type Artifact struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	A2UI bool   `json:"a2ui,omitempty"`
}
type Choice struct {
	ID string `json:"id"`
	// Label is provider-supplied display text and is never translated.
	Label string `json:"label"`
	// LabelKey is set only for Bot-owned copy. Presenters resolve it in their
	// display locale, without changing ID or inventing an unavailable choice.
	LabelKey string `json:"labelKey"`
	// Scope records the native decision's reach (for example once, session,
	// always, turn, or rule). Adapters determine it; presenters never promote it.
	Scope   string `json:"scope"`
	Details string `json:"details"`
}
type Question struct {
	Constraints string   `json:"constraints,omitempty"`
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Secret      bool     `json:"secret"`
	Required    bool     `json:"required"`
	Multiple    bool     `json:"multiple"`
	Type        string   `json:"type"`
	Options     []Choice `json:"options"`
}

// ApprovalSection keeps explanatory labels separate from native permission payloads.
type ApprovalSection struct {
	TitleKey string `json:"titleKey"`
	Text     string `json:"text"`
}

// ApprovalResolution is attached only after an original native request is
// resolved and its selected response is known. Empty means no decision fact.
type ApprovalResolution struct {
	ChoiceID string `json:"choiceId"`
	Outcome  string `json:"outcome"` // allowed, declined, cancelled, or handled.
	Scope    string `json:"scope,omitempty"`
}

// ApprovalCommand describes a fully understood native execution request.
type ApprovalCommand struct {
	Tool              string `json:"tool"`
	Line              string `json:"line"`
	Directory         string `json:"directory"`
	BypassSandbox     *bool  `json:"bypassSandbox"`
	WaitMsBeforeAsync *int64 `json:"waitMsBeforeAsync,omitempty"`
	Summary           string `json:"summary,omitempty"`
}

type Approval struct {
	// UserOnlyReason is retained for wire compatibility with older peers. New
	// Worker approval flows do not use it for routing or decision authority.
	UserOnlyReason string `json:"userOnlyReason,omitempty"`

	// ChannelDisclosure is an adapter-verified presentation of otherwise
	// opaque details. Nil leaves those details on the original desktop card.
	// It never changes the native catalog or Worker ownership.
	ChannelDisclosure *ApprovalDisclosure `json:"-"`
	// FileChange requires a confirmed full preview before a phone decision.
	FileChange bool `json:"-"`
	// A bounded native diff preview must not authorize a phone decision
	// when any of the requested file changes could not be retained.
	DiffOmitted bool `json:"-"`

	// NativeID preserves the native identity when a host uses a source-scoped
	// presentation reference. Never accepted from renderer JSON as authority.
	NativeID string `json:"-"`
	// Presentation keys never participate in approval identity or decisions.
	TitleKey  string `json:"titleKey"`
	NoticeKey string `json:"noticeKey"`
	TaskTitle string `json:"taskTitle"`
	TaskID    string `json:"-"` // host-only Worker source for delivery routing; never decision authority
	// Owner is set by the backend from the native session/thread binding.
	// Empty means unknown and must not be treated as independent task work.
	Owner string `json:"owner,omitempty"`
	// HistoryOnly preserves the result after the native decision has closed,
	// including when its acknowledgement is unknown.
	HistoryOnly bool `json:"historyOnly,omitempty"`
	// Available is original-owner evidence. Nil leaves availability to the
	// containing Runtime/observation for older adapters.
	Available   *bool               `json:"available,omitempty"`
	Sections    []ApprovalSection   `json:"sections"`
	ID          string              `json:"id"`
	SeenAt      int64               `json:"seenAt,omitempty"` // first native appearance, Unix microseconds
	Command     *ApprovalCommand    `json:"command,omitempty"`
	TurnKey     string              `json:"turnKey"`
	Title       string              `json:"title"`
	Action      string              `json:"action"`
	Target      string              `json:"target"`
	Description string              `json:"description"`
	Details     string              `json:"details"`
	Status      string              `json:"status"`
	Resolution  *ApprovalResolution `json:"resolution,omitempty"`
	Choices     []Choice            `json:"choices"`
	Questions   []Question          `json:"questions"`
	URL         string              `json:"url"`
}

// Terminal reports whether the native owner has settled the approval.
// In particular sent/sending/dispatching are not native completion receipts.
func (a Approval) Terminal() bool {
	switch a.Status {
	case "resolved", "answered", "expired", "dismissed", "superseded", "cancelled", "canceled", "completed":
		return true
	}
	return false
}

type ApprovalDisclosure struct {
	Tool, Effect, Scope    string
	CommandLine, Directory string
	Grants                 map[string]string
}

// GuardianEligible reports whether the resident Bot can inspect and decide a
// pending Worker approval through the bridge without crossing user-only gates.
// GuardianEligible is deprecated. Worker approval ownership is determined by
// Owner and pending state, while safety context is handled by the Bot and Runtime.
func (a Approval) GuardianEligible() bool {
	return a.Owner == "task" && a.WorkerRestriction() == ""
}

// WorkerRestriction is also the allowlist for reasons supplied by peers.
// A status notice never conveys the authority to decide.
// WorkerRestriction is deprecated. It is retained for compatibility with old
// snapshots and peers and must not be used to route a Worker approval.
func (a Approval) WorkerRestriction() string {
	switch a.UserOnlyReason {
	case "manual_review", "sensitive", "external_authorization", "unsupported_form", "unsupported_request", "extended_scope", "incomplete_request", "opaque_request":
		return a.UserOnlyReason
	case "":
	default:
		return "unsupported_request"
	}
	if a.URL != "" {
		return "external_authorization"
	}
	fields := make(map[string]bool, len(a.Questions))
	for _, q := range a.Questions {
		if q.Secret {
			return "sensitive"
		}
		if q.ID == "" || fields[q.ID] {
			return "unsupported_form"
		}
		fields[q.ID] = true
		options := make(map[string]bool, len(q.Options))
		for _, opt := range q.Options {
			if opt.ID == "" || options[opt.ID] || opt.Details != "" {
				return "unsupported_form"
			}
			options[opt.ID] = true
		}
	}
	if len(a.Choices) == 0 || a.DiffOmitted {
		return "incomplete_request"
	}
	seen := make(map[string]bool, len(a.Choices))
	for _, choice := range a.Choices {
		if choice.ID == "" || seen[choice.ID] {
			return "incomplete_request"
		}
		seen[choice.ID] = true
		if choice.Details != "" || choice.Scope == "rule" || choice.Scope == "always" || choice.Scope == "allow_always" || choice.Scope == "reject_always" {
			return "extended_scope"
		}
	}
	return ""
}

type Reference struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Kind        string `json:"kind"`
}

// DraftReferencePosition is optional renderer layout metadata. Offset counts
// UTF-16 code units in Text; it is never used to resolve or authorize a reference.
type DraftReferencePosition struct {
	ID     string `json:"id"`
	Offset int    `json:"offset"`
}
type Draft struct {
	// AfterSubmissionID is a write-only hint for an edit queued after a send.
	AfterSubmissionID  string                   `json:"afterSubmissionId,omitempty"`
	ReferencePositions []DraftReferencePosition `json:"referencePositions,omitempty"`
	Notice             string                   `json:"notice"`
	// CleanupPending is a confirmed send whose local cleanup has not persisted.
	// PendingSend is an original submission with no confirmed terminal receipt.
	CleanupPending         bool           `json:"cleanupPending,omitempty"`
	RejectedCleanupPending bool           `json:"rejectedCleanupPending,omitempty"`
	PendingSend            bool           `json:"pendingSend,omitempty"`
	ReceiptPending         bool           `json:"receiptPending,omitempty"` // the original submission still has a live response pending
	ConsumedFileIDs        []string       `json:"consumedFileIds,omitempty"`
	Revision               uint64         `json:"revision"`
	Text                   string         `json:"text"`
	ReferenceIDs           []string       `json:"referenceIds"`
	Quoted                 *QuotedMessage `json:"quoted,omitempty"`
}
type RuntimeSettings struct {
	Runtime     string `json:"runtime"`
	CLIPath     string `json:"cliPath"`
	CaelisStore string `json:"caelisStore,omitempty"`
}
type RuntimeCheck struct {
	Saved     bool   `json:"saved"`
	Connected bool   `json:"connected"`
	Message   string `json:"message"`
}
type Submission struct {
	// Foreground marks a direct send from the active composer. It grants no authority.
	Foreground bool `json:"foreground,omitempty"`
	// IngressFence is a Control-owned generation selected by a remote channel.
	// NativeIngressFence is set by Control and checked under the adapter's
	// submission lock immediately before any native dispatch.
	IngressFence       string `json:"-"`
	NativeIngressFence string `json:"-"`
	// ScreenInput is host-only acquisition provenance, not an instruction or
	// authority grant. Adapters recheck the resident model before dispatch.
	ScreenInput bool `json:"-"`
	// Scheduled is host-only presentation provenance, not an authorization grant.
	Scheduled bool `json:"-"`
	// HostNotice hides host-authored evidence; it is never a permission grant.
	HostNotice bool `json:"-"`
	// SystemSource is producer provenance for observation, never authority.
	SystemSource      SystemSource `json:"-"`
	SystemFingerprint string       `json:"-"`
	// SystemOwner fences an independently produced native notice before dispatch.
	SystemOwner string `json:"-"`
	// OriginRequests is host-captured registration provenance, not a grant.
	OriginRequests []string `json:"-"`
	// ModelInputOverride carries an async answer or user-selected upload metadata.
	// The visible user body remains Text and is retained under the original ID.
	ModelInputOverride string `json:"-"`
	// UploadOnlyOverride distinguishes metadata added to ordinary input
	// from an answer that already had a private model envelope.
	UploadOnlyOverride bool `json:"-"`
	// AttachmentOffsets are host-owned byte positions in Text, one per input file.
	AttachmentOffsets []int          `json:"-"`
	ID                string         `json:"id"`
	Text              string         `json:"text"`
	FileIDs           []string       `json:"fileIds"`
	ReferenceIDs      []string       `json:"referenceIds"`
	Quoted            *QuotedMessage `json:"quoted,omitempty"` // channel-neutral user context, never decision authority
}
type Receipt struct {
	ChatOwner string `json:"-"` // native conversation that owns this receipt
	Replayed  bool   `json:"-"` // admission read a prior request without a new dispatch
	// Deferred means admission refused before creating any native operation.
	// Only meaningful with rejected; the same ID may safely wait and try again.
	Deferred bool   `json:"deferred,omitempty"`
	ID       string `json:"id"`
	Outcome  string `json:"outcome"` // sent, accepted, rejected or unknown; never inferred from prose.
	// Pending reports an unresolved request under live observation. It is never persisted across restarts.
	Pending    bool   `json:"pending,omitempty"`
	CheckIssue string `json:"checkIssue,omitempty"` // failed or unavailable lookup, independent of delivery
	Rejection  string `json:"rejection,omitempty"`  // sanitized classification of a Worker input refusal
	Message    string `json:"message"`
}

// SteerQueue binds the admission decision to ctx before file preparation or
// resident locks. Even a normal prompt carries that decision through Submit.
type SteerQueue interface {
	ReserveSteer(context.Context, Submission) (context.Context, SteerReservation, Receipt)
}

type SteerReservation interface {
	ChatOwner() string
	TurnKey() string
	ReceivedAt() int64
	Wait(context.Context) (context.Context, Receipt)
	DeferRecovery()
	Release()
}

// AwaitSteer handles callers that bypass the composer. A previously bound
// context never acquires a second slot, including inside the resident lock.
func AwaitSteer(ctx context.Context, queue SteerQueue, in Submission) (context.Context, SteerReservation, Receipt) {
	ctx, slot, prior := queue.ReserveSteer(ctx, in)
	if slot != nil {
		ctx, prior = slot.Wait(ctx)
	}
	return ctx, slot, prior
}

// SubmissionReceiptReader reads an existing native submission by its original ID.
// A result includes its native owner. A missing record returns an empty receipt.
type SubmissionReceiptReader interface {
	ReadSubmissionReceipt(id string) Receipt
}
type Decision struct {
	ID      string              `json:"id"`
	Choice  string              `json:"choice"`
	Answers map[string][]string `json:"answers"`
}

// DecisionValidationError means the adapter rejected fields before writing any
// native response. The caller may correct the same original request safely.
type DecisionValidationError struct{ Message string }

func (e DecisionValidationError) Error() string { return e.Message }

// Wails preserves this structured cause. Never classify an uncertain transport
// error by its human-readable message.
func (e DecisionValidationError) MarshalJSON() ([]byte, error) {
	return []byte(`{"code":"decision_not_dispatched"}`), nil
}

// InputFile is host-only. UI supplies opaque IDs resolved by the native selector.
type InputFile struct{ Name, Path string }
type Engine interface {
	Connect(context.Context) error
	Snapshot() Snapshot
	Submit(context.Context, Submission, []InputFile) (Receipt, error)
	Interrupt(context.Context) error
	Decide(context.Context, Decision) error
	Close(context.Context) error
}

// ExecutionSettings applies at the provider's next supported request boundary.
// Already-issued model requests and native approval targets are never rewritten.
// Empty Model inherits the current provider's configured default.
type ExecutionSettings struct {
	Model        string `json:"model"`
	Effort       string `json:"effort"`
	ServiceTier  string `json:"serviceTier"`
	ApprovalMode string `json:"approvalMode"`
}

// WorkExecutionSettings selects only the model for newly delegated work.
// Empty Model means Runtime default, then Bot fallback. Permissions are separate.
type WorkExecutionSettings struct {
	Profile     string `json:"profile,omitempty"`
	Model       string `json:"model"`
	Effort      string `json:"effort"`
	ServiceTier string `json:"serviceTier"`
}
type ModelOption struct {
	Profile            string        `json:"profile,omitempty"`
	ImageInput         *bool         `json:"imageInput"`
	Model              string        `json:"model"`
	Name               string        `json:"name"`
	Description        string        `json:"description"`
	Default            bool          `json:"default"`
	DefaultEffort      string        `json:"defaultEffort"`
	Efforts            []string      `json:"efforts"`
	ServiceTiers       []ServiceTier `json:"serviceTiers"`
	DefaultServiceTier string        `json:"defaultServiceTier,omitempty"`
}
type ServiceTier struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type RuntimeStatus struct {
	Bundled       bool   `json:"bundled,omitempty"`
	LatestVersion string `json:"latestVersion"`
	UpdateState   string `json:"updateState"` // available, current, or empty (not checked)
	Installed     bool   `json:"installed"`
	Path          string `json:"path"`
	Version       string `json:"version"`
	Message       string `json:"message"`
}
