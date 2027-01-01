package backend

import (
	"context"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Renderer exposes just the UI contract to Wails. Embedding *Service here
// would also publish host lifecycle, storage and resident configuration.
type Renderer struct{ rendererMethods }

func NewRenderer(service *Service) *Renderer {
	return &Renderer{service}
}

// contract-gen derives the TypeScript method names from this interface.
type rendererMethods interface {
	// Conversation and resident decisions
	Snapshot() api.Snapshot
	ChatSnapshot(revision uint64, botStatus string, processEpoch string) api.ChatUpdate
	ComposerSnapshot() api.Snapshot
	ComposerPrediction(ctx context.Context, epoch, id string, live bool) string
	CancelComposerPrediction(id string)
	PredictionsEnabled() bool
	SetPredictionsEnabled(enabled bool) error
	LoadEarlier(ctx context.Context) error
	Draft() api.Draft
	SaveDraft(d api.Draft) (api.Draft, error)
	Submit(ctx context.Context, input api.Submission) (api.Receipt, error)
	SubmitChatAnswers(ctx context.Context, id, text, source string) (api.Receipt, error)
	Interrupt(ctx context.Context) error
	Decide(ctx context.Context, d api.Decision) error
	AnswerQuestion(ctx context.Context, shortID, binding, value, requestID string) string
	DismissQuestion(ctx context.Context, shortID, binding, requestID string) string
	ReadQuestionReceipt(shortID, binding, receiptKey string) string
	PetSnapshotUpdate(revision uint64, botStatus, processEpoch string) api.ChatUpdate
	DismissPreview(key string) error
	MediaImage(id string, thumbnail bool) (string, error)
	ScreenImage(id string, thumbnail bool) (string, error)
	RevealArtifact(id string) error
	OpenMessageLink(value string) error

	// Task observation, input and original receipts
	WorkerTasks() []api.Task
	WorkerTaskHistory(ctx context.Context, id, before string) (api.TaskConversation, error)
	WorkerTaskObservation(ctx context.Context, id string) (api.WorkerTaskObservation, error)
	WorkerTaskUpdates(ctx context.Context, id string, known map[string]string) (api.WorkerTaskChanges, error)
	WorkerTaskReceipt(ctx context.Context, id, request string) api.Receipt
	ContinueWorkerTask(ctx context.Context, id, request, text string) api.Receipt
	SteerWorkerTask(ctx context.Context, id, request, text, token string) api.Receipt
	StopWorkerTask(ctx context.Context, id, token string) string
	SendWorkerAttachments(ctx context.Context, id, request, text, token string, ids []string) api.Receipt
	WorkerFileCopy(id string, refresh bool) (api.TaskFileCopy, error)
	OpenApprovalURL(id string) error
	ApprovalPage(ctx context.Context, id string) (api.WorkURLPage, error)
	SubmitApprovalPage(ctx context.Context, id, request, revision string, values map[string]string) (api.WorkURLReceipt, error)
	ApprovalPageOperation(ctx context.Context, id, request string) (api.WorkURLReceipt, error)

	// Connections and local setup
	Reconnect(ctx context.Context) error
	CancelLogin(ctx context.Context) error
	OpenConnectionHelp() error
	RuntimeSettings() api.RuntimeSettings
	SetupOverview() api.SetupOverview
	SetupProfile(id string) (api.RuntimeSettings, error)
	InspectSetup(ctx context.Context, v api.RuntimeSettings) (api.SetupState, error)
	InspectSavedSetup(ctx context.Context, runtime string) (api.SetupState, error)
	RefreshSavedSetup(ctx context.Context, runtime string) (api.SetupState, error)
	SetupCatalog(ctx context.Context, v api.SetupRequest) ([]api.SetupChoice, error)
	ApplySetup(ctx context.Context, v api.SetupRequest) (api.SetupState, error)
	ActivateRuntime(ctx context.Context, v api.RuntimeSettings) error
	SetupInstallProgress() api.SetupInstallProgress
	CancelSetupOperation() bool
	RuntimeConnectionCatalog(ctx context.Context, kind string, settings *api.RuntimeSettings) (api.RuntimeConnectionCatalog, error)
	StartRuntimeConnection(ctx context.Context, r api.RuntimeConnectionInput) (api.RuntimeFlow, error)
	AdvanceRuntimeConnection(ctx context.Context, r api.RuntimeFlowAction) (api.RuntimeFlow, error)
	WaitRuntimeConnection(ctx context.Context, id string, after int) (api.RuntimeFlow, error)
	CancelRuntimeConnection(ctx context.Context, id string) error

	// Preferences and diagnostics
	ExecutionOptions() (api.ExecutionOptions, error)
	ExecutionSettings() (api.ExecutionSettings, error)
	SavedExecutionSettings() api.ExecutionSettings
	SaveExecutionSettings(ctx context.Context, v api.ExecutionSettings) error
	WorkExecutionSettings() api.WorkExecutionSettings
	SaveWorkExecutionSettings(ctx context.Context, v api.WorkExecutionSettings) error
	Models(ctx context.Context) ([]api.ModelOption, error)
	RuntimeDefaultModel() *api.WorkExecutionSettings
	SetupModels(ctx context.Context, id string) ([]api.ModelOption, error)
	ModelSourceQuota(ctx context.Context, id string) (api.ModelSourceQuota, error)
	SaveSelectedModel(ctx context.Context, scope, id string, v api.WorkExecutionSettings) error
	RuntimeExperiments(ctx context.Context) (api.RuntimeExperiments, error)
	ChangeRuntimeExperiments(ctx context.Context, v api.RuntimeExperimentChange) (api.RuntimeExperiments, error)
	RuntimeConfiguration(ctx context.Context) (api.RuntimeConfiguration, error)
	ChangeRuntimeConfiguration(ctx context.Context, r api.RuntimeConfigurationChange) (api.RuntimeMutationResult, error)
	ProfileConfiguration(ctx context.Context, id string) (api.RuntimeConfiguration, error)
	ChangeProfileConfiguration(ctx context.Context, id string, v api.RuntimeConfigurationChange) (api.RuntimeMutationResult, error)
	LocalWorkerSelection() (api.LocalWorkerSettings, error)
	InspectLocalWorker(runtime string) (api.LocalWorkerSettings, error)
	SaveLocalWorkerModel(v api.WorkExecutionSettings) (api.LocalWorkerSettings, error)
	NativePlugins() ([]api.NativePlugin, error)
	DiagnosticReport() ([]byte, error)

	// User-managed machines and pairing
	Machines() []api.Machine
	InspectMachine(id, runtime string) (api.Machine, error)
	ManageMachine(in api.MachineMutation) api.MachineMutationResult
	MachineMutation(id string) api.MachineMutationResult
	WorkerSharing() api.WorkerSharing
	SetWorkerReception(enabled bool) (api.WorkerSharing, error)
	RefreshWorkerSharing() api.WorkerSharing
	RevokeWorkerPeer(peer string) error
	ConnectBot(in api.BotConnectionInput) (api.Machine, error)
	RecoverBotWork(id string) (api.Machine, error)
	DecideWorkerPairing(in api.WorkerPairingDecision) error
	SSHHosts() (api.SSHHosts, error)
	StartSSHConnection(in api.SSHTarget) (api.SSHConnectionStatus, error)
	SSHConnectionStatus(in api.SSHTarget) api.SSHConnectionStatus
	AnswerSSH(in api.SSHAnswer) error
}
