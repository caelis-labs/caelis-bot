package backend

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/chatlog"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
	"github.com/caelis-labs/caelis-bot/internal/messageimage"
	"github.com/caelis-labs/caelis-bot/internal/plugins"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
	"github.com/caelis-labs/caelis-bot/internal/screeninput"
	"github.com/caelis-labs/caelis-bot/internal/workerfiles"
)

// Service is the Wails boundary. Engine owns execution; desktop owns surfaces and
// selection. Neither panel visibility nor renderer lifetime closes this service.
type Service struct {
	prediction         prediction // guarded by engineMu
	predictionFile     string
	predictionsEnabled bool

	legacyRemoteCommand         func(api.Item) bool
	processEpoch                string // Protected with engine by engineMu; revisions belong to this binding.
	workerInteractionMu         sync.RWMutex
	chat                        *chatlog.Log
	workerInteractionLog        *chatlog.Log
	localWorkers                api.LocalWorkerController
	workerSharing               api.WorkerSharingController
	workerInteractions          any
	workerFiles                 api.TaskFileReader
	registerRead                func(api.Task, api.Item) *api.WorkerReadFile
	workerDrafts                func(string, []string) ([]api.InputFile, error)
	workerView                  api.WorkerTaskViewer // Guarded by mu.
	workerQuestions             func(string) []api.QuestionCard
	workerPendingInputs         func() map[string]bool
	workerTaskApprovals         func() []api.Approval
	workerFileRoot              string
	workerInputs                *workerfiles.Inputs
	uploadArtifactCopies        *workerfiles.Outputs
	workerInputsError           error
	machines                    api.MachineController
	admission                   sync.RWMutex
	recoveryMu                  sync.Mutex
	recoveries                  map[string]*recoveryFlight // By route epoch. Nil after shutdown.
	recoveryGeneration          uint64
	restarting                  bool
	setupRequired               bool
	setup                       api.SetupController
	providers                   []api.ProviderInfo
	manageRuntime               func(context.Context, string, api.RuntimeSettings) (api.RuntimeStatus, error)
	switchGuard                 func() error
	executionFile               string
	executionSettings           api.ExecutionSettings
	workExecutionFile           string
	workExecutionSettings       api.WorkExecutionSettings
	configurationMu             sync.Mutex
	runtimeWriteMu              sync.Mutex // Serializes active route and connection file publication.
	runtimeFile                 string
	runtimeSettings             api.RuntimeSettings
	runtimeLoadError            error
	pendingDraft                *api.Submission
	pendingDraftRevision        uint64
	quotedDraftReceipt          api.Receipt
	draftSend                   *draftSend
	reservedFiles               map[string]bool
	draftReconcileMu            sync.Mutex
	outbox                      []outgoingMessage
	botStatus                   func() string
	beforeInterrupt             func()
	userActivity                func() func()
	interaction                 func()
	mu                          sync.Mutex
	presentationRevision        uint64 // Local visible state independent of the engine and chat log.
	draft                       api.Draft
	draftClear                  draftClear
	draftFile                   string
	draftLoadError              error
	draftNotice                 string
	dismissed, presentationFile string
	engine                      api.Engine
	engineMu                    sync.RWMutex
	replyRoutes                 *replyroute.Store
	residentSubmitter           func(api.Engine) func(context.Context, api.Submission, []api.InputFile) (api.Receipt, error)
	residentEngines             func() []api.Engine
	botPlugins                  func(context.Context) (plugins.Snapshot, error)
	submitUser                  func(context.Context, api.Submission, []api.InputFile) (api.Receipt, error)
	files                       func([]string) ([]api.InputFile, error)
	consumeFiles                func([]string) error
	pinDraftFiles               func(string, []string, []api.InputFile) error
	draftFileSubmissions        func() []string
	submissionObserver          func(api.Submission, []api.InputFile, api.Receipt)
	commandHandler              func(context.Context, api.Submission) (api.Receipt, bool, error)
	questionDismisser           func(context.Context, string, string, string) string
	questionProjector           func([]api.Item) ([]api.Item, uint64)
	questionRevision            func() uint64
	chatQuestions               func() []api.QuestionCard
	questionReceiptReader       func(string, string, string) string
	questionAnswerer            func(context.Context, string, string, string, string) string
	controlNotices              func() ([]api.Item, uint64)
	openURL                     func(string) error
	reveal                      func(string) error
	screenMedia                 *screeninput.Media
	screenMediaError            error
	messageMedia                *messageimage.Store
	messageMediaError           error
}

type recoveryFlight struct {
	done              chan struct{}
	cancel            context.CancelFunc
	err               error
	retryObservations bool
}

func NewService(engine api.Engine, files func([]string) ([]api.InputFile, error), consume func([]string) error, openURL, reveal func(string) error) *Service {
	return &Service{
		processEpoch: rand.Text(), recoveries: make(map[string]*recoveryFlight),
		engine: engine, files: files, consumeFiles: consume, openURL: openURL, reveal: reveal,
		draft: api.Draft{ReferenceIDs: []string{}},
	}
}

// currentEngine keeps read-only UI polling race-free while the resident owner
// is replaced inside the native process. Admission fences all effects.
func (s *Service) currentEngine() api.Engine {
	s.engineMu.RLock()
	defer s.engineMu.RUnlock()
	return s.engine
}

func (s *Service) setEngine(engine api.Engine) {
	s.engineMu.Lock()
	s.prediction.stop()
	if old, ok := s.engine.(predictionSource); ok {
		old.RetirePrediction()
	}
	s.engine = engine
	s.processEpoch = rand.Text()
	s.engineMu.Unlock()
}

// Capture the revision owner before calling it. An outgoing read can finish
// after replacement, but it must retain its outgoing epoch.
func (s *Service) engineObservation() (api.Engine, string) {
	s.engineMu.RLock()
	defer s.engineMu.RUnlock()
	return s.engine, s.processEpoch
}
func (s *Service) observationCurrent(epoch string) bool {
	_, current := s.engineObservation()
	return epoch == current
}

// NativePlugins is queried only while the composer menu is open. An adapter
// without a scoped native catalog contributes no native plugin rows.
func (s *Service) NativePlugins() ([]api.NativePlugin, error) {
	s.admission.RLock()
	engine := s.currentEngine()
	s.admission.RUnlock()
	provider, ok := engine.(api.NativePluginSource)
	if !ok {
		return []api.NativePlugin{}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return provider.NativePlugins(ctx)
}
func (s *Service) SetBotPluginSource(source func(context.Context) (plugins.Snapshot, error)) {
	s.mu.Lock()
	s.botPlugins = source
	s.mu.Unlock()
}

// A composer plugin reference is a visible per-turn request, not an execution
// grant. Resolve it against the host catalog at admission while retaining the
// original draft/receipt identity. Ordinary Skill references reach the adapter.
func (s *Service) resolvePluginReferences(ctx context.Context, engine api.Engine, input api.Submission) (api.Submission, error) {
	var botIDs, nativeIDs []string
	seen := map[string]bool{}
	remaining := make([]string, 0, len(input.ReferenceIDs))
	for _, id := range input.ReferenceIDs {
		if seen[id] {
			return input, errors.New("插件引用重复，请重新选择")
		}
		seen[id] = true
		switch {
		case strings.HasPrefix(id, "bot-plugin:"):
			botIDs = append(botIDs, strings.TrimPrefix(id, "bot-plugin:"))
		case strings.HasPrefix(id, "codex-plugin:"):
			nativeIDs = append(nativeIDs, strings.TrimPrefix(id, "codex-plugin:"))
		default:
			remaining = append(remaining, id)
		}
	}
	if len(botIDs)+len(nativeIDs) == 0 {
		return input, nil
	}
	if len(botIDs)+len(nativeIDs) > 8 {
		return input, errors.New("一次最多引用 8 个插件")
	}
	var names []string
	if len(botIDs) > 0 {
		s.mu.Lock()
		source := s.botPlugins
		s.mu.Unlock()
		if source == nil {
			return input, errors.New("插件目录暂不可用，请重新选择")
		}
		catalog, err := source(ctx)
		if err != nil || catalog.SyncState != "" {
			return input, errors.New("插件状态暂未就绪，请稍后再试")
		}
		for _, id := range botIDs {
			found := false
			for _, item := range catalog.Items {
				if item.ID == id && item.Installed && item.Enabled && slices.Contains([]string{"enabled", "ready", "update_available"}, item.Status) {
					names = append(names, "Bot: "+strconv.Quote(item.Title))
					found = true
					break
				}
			}
			if !found {
				return input, errors.New("引用的 Bot 插件已不可用，请重新选择")
			}
		}
	}
	if len(nativeIDs) > 0 {
		provider, ok := engine.(api.NativePluginSource)
		if !ok {
			return input, errors.New("当前运行时没有原生插件目录")
		}
		catalog, err := provider.NativePlugins(ctx)
		if err != nil {
			return input, errors.New("原生插件目录暂不可用，请稍后再试")
		}
		for _, id := range nativeIDs {
			found := false
			for _, item := range catalog {
				if item.ID == id && item.Source == "codex" {
					names = append(names, "Codex: "+strconv.Quote(item.Name))
					found = true
					break
				}
			}
			if !found {
				return input, errors.New("引用的原生插件已不可用，请重新选择")
			}
		}
	}
	input.ReferenceIDs = remaining
	hint := "\n\n引用插件：" + strings.Join(names, "；")
	if len(input.Text)+len(hint) > 256<<10 {
		return input, errors.New("消息和插件引用超过长度限制")
	}
	input.Text += hint
	return input, nil
}
func (s *Service) Snapshot() api.Snapshot { return s.snapshot(false, false) }

func (s *Service) snapshot(recent, chatView bool) api.Snapshot {
	// Capture local versions before projection. If an independent change lands
	// during projection, this result keeps the older revision and the next poll
	// must observe the newer state instead of accepting a stale projection.
	s.mu.Lock()
	engine, epoch := s.engineObservation()
	localRevision := s.presentationRevision
	controlNotices := s.controlNotices
	questionProjector, questionRevision, chatQuestions := s.questionProjector, s.questionRevision, s.chatQuestions
	// Original receipts/outbox echoes may precede the latest input boundary.
	// Never let the presentation optimization hide evidence needed to settle them.
	needsFull := s.draftSend != nil && s.draftSend.Outcome == "" || len(s.outbox) != 0
	s.mu.Unlock()
	var native api.Snapshot
	if source, ok := engine.(api.RecentSource); recent && ok && !needsFull {
		native = source.RecentSnapshot()
	} else {
		native = engine.Snapshot()
	}
	v := s.decorate(native, epoch)
	if s.chat != nil {
		s.reconcileTaskStartCards()
		if chatView {
			s.chat.Observe(approvalNotices(v.Approvals))
		}
		chatRevision := s.chat.Revision()
		var items []api.Item
		var earlier bool
		if recent && !needsFull {
			items, earlier = s.chat.RecentSnapshot(v.CurrentTurn)
		} else {
			items, earlier = s.chat.Snapshot()
		}
		if !chatView {
			items = slices.DeleteFunc(items, func(item api.Item) bool { return item.Kind == "approvalNotice" })
		}
		for i := range items {
			items[i] = s.presentChatItem(items[i])
		}
		knownInput := make(map[string]bool, len(items))
		knownToolResult := make(map[string]bool, len(items))
		for _, item := range items {
			if item.Kind == "user" && item.RequestID != "" {
				knownInput[item.RequestID] = true
			}
			if item.HasToolResult() {
				knownToolResult[item.ID] = true
			}
		}
		for _, item := range v.Items {
			if item.Kind == "user" && strings.HasPrefix(item.ID, "outgoing:") && !knownInput[item.RequestID] {
				items = append(items, item) // only the transient sending bubble
			} else if item.Kind != "user" && item.Kind != "assistant" && item.Kind != "controlNotice" && item.Kind != "approvalNotice" && !(item.Kind == "tool" && knownToolResult[item.ID]) {
				items = append(items, item)
			}
		}
		v.Items, v.HasEarlier = items, earlier
		v.Revision += chatRevision
	}
	if controlNotices != nil && s.chat == nil {
		items, revision := controlNotices()
		v.Items = append(v.Items, items...)
		v.Revision += revision
	}
	if questionProjector != nil {
		var revision uint64
		v.Items, revision = questionProjector(v.Items)
		v.Revision += revision
	} else if questionRevision != nil {
		v.Revision += questionRevision()
	}
	v.Revision += localRevision
	// The recent pet view shares only the presented inbox, independent of
	// the current-turn preview. Never reconstruct questions from history.
	if (chatView || recent) && chatQuestions != nil {
		questions := chatQuestions()
		v.InteractionQuestions = &questions
	}
	// These collections are required arrays on the renderer contract. Adapters
	// may leave them nil while starting, idle, or after the last approval ends.
	if v.Items == nil {
		v.Items = []api.Item{}
	}
	if v.Approvals == nil {
		v.Approvals = []api.Approval{}
	}
	if v.References == nil {
		v.References = []api.Reference{}
	}
	return v
}
func (s *Service) decorate(v api.Snapshot, epoch string) api.Snapshot {
	v.ProcessEpoch = epoch
	if !s.PredictionsEnabled() {
		v.PredictionKey = ""
	}
	if owner, ok := s.workerInteractionOwner().(interface {
		RetainedApprovalState() ([]api.Approval, uint64)
	}); ok {
		approvals, revision := owner.RetainedApprovalState()
		v.Approvals = append(v.Approvals, approvals...)
		v.Revision += revision
	}
	v = v.WithoutWorkerApprovals()
	// Native automatic-review facts remain in adapter history and diagnostics.
	// They are not an independent user message or an actionable approval.
	v.Reviews = nil
	if SetupRequired(s) {
		v.ConnectionIssue = "setup_required"
		v.CanSend, v.CanSteer = false, false
	}
	v.Activity = currentActivity(v)
	s.mu.Lock()
	var pendingSend draftSend
	if s.draftSend != nil {
		pendingSend = *s.draftSend
	}
	s.mu.Unlock()
	if pendingSend.ID != "" && pendingSend.Outcome == "" {
		s.observeDraftReceipt(pendingSend, s.readDraftReceipt(s.currentEngine(), v, pendingSend))
	}
	s.mu.Lock()
	if s.quotedDraftReceipt.ID != "" {
		receipt := s.quotedDraftReceipt
		v.QuotedReceipt = &receipt
	}
	v = s.presentOutgoing(v)
	pending := s.pendingDraft
	pendingRevision := s.pendingDraftRevision
	status := s.botStatus
	if pending != nil && v.LastReceipt.ID == pending.ID && (v.LastReceipt.Outcome == "accepted" || v.LastReceipt.Outcome == "rejected") {
		s.pendingDraft = nil
	}
	if pending == nil || v.LastReceipt.ID != pending.ID || v.LastReceipt.Outcome != "accepted" {
		pending = nil
	}
	s.mu.Unlock()
	if pending != nil {
		if s.consumeFiles != nil {
			s.consumeFiles(pending.FileIDs)
		}
		s.clearDraftAtRevision(*pending, pendingRevision)
	}
	if status != nil {
		v.BotStatus = status()
		if v.Message == "" {
			v.Message = v.BotStatus
		}
	}
	// Copy presentation items so native history and model context stay intact.
	v.Items = append([]api.Item(nil), v.Items...)
	for i := range v.Items {
		v.Items[i] = s.presentChatItem(v.Items[i])
	}
	return s.presentation(v)
}

func (s *Service) presentChatItem(item api.Item) api.Item {
	item = screeninput.Present(item)
	if item.Screen != nil {
		item.Screen.Images = s.screenMedia.Images(item.RequestID)
	} else if item.Kind == "user" {
		item.Media = s.messageMedia.Presentation(item.RequestID)
	}
	return item
}
func (s *Service) SetBotStatus(f func() string) { s.mu.Lock(); s.botStatus = f; s.mu.Unlock() }

// PetSnapshot bounds the default surface payload. History remains available on
// explicit request; a new user message starts a new preview boundary.
func (s *Service) PetSnapshot() api.Snapshot {
	snapshot := s.snapshot(true, false)
	items := make([]api.Item, 0, 3)
	for _, item := range snapshot.Items {
		if snapshot.CurrentTurn != "" && item.TurnKey != snapshot.CurrentTurn {
			continue
		}
		if item.Kind == "user" {
			items = items[:0]
		}
		if item.Kind != "user" && item.Kind != "assistant" && item.Kind != "activity" {
			continue
		}
		for i, old := range items {
			if old.Kind == item.Kind {
				items = append(items[:i], items[i+1:]...)
				break
			}
		}
		item.Details = ""
		item.Artifacts = nil
		text := []rune(item.Text)
		// The latest assistant response remains complete for hover reading;
		// bound the number of messages, not the Markdown source mid-structure.
		if item.Kind != "assistant" && len(text) > 1000 {
			item.Text = string(text[:1000]) + "…"
		}
		items = append(items, item)
	}
	snapshot.Items = items
	snapshot.References = nil
	approvals := make([]api.Approval, 0)
	for _, a := range snapshot.Approvals {
		if a.Status != "resolved" {
			approvals = append(approvals, a)
		}
	}
	snapshot.Approvals = approvals
	// The bubble acknowledges only the bounded, visible preview. Computing its
	// key before the current-turn filter can fence an invisible older result.
	return s.presentation(snapshot)
}
func (s *Service) snapshotUnchanged(revision uint64, botStatus string, processEpoch string, workerRevision uint64) bool {
	s.mu.Lock()
	engine, epoch := s.engineObservation()
	status := s.botStatus
	localRevision := s.presentationRevision
	controlNotices := s.controlNotices
	questionRevision := s.questionRevision
	needsReconcile := s.draftSend != nil && s.draftSend.Outcome == ""
	s.mu.Unlock()
	currentStatus := ""
	if status != nil {
		currentStatus = status()
	}
	if source, ok := engine.(api.RevisionSource); ok && processEpoch == epoch && !needsReconcile && revision != 0 && currentStatus == botStatus {
		combined := source.Revision() + localRevision + workerRevision
		if questionRevision != nil {
			combined += questionRevision()
		}
		if owner, ok := s.workerInteractionOwner().(interface {
			RetainedApprovalState() ([]api.Approval, uint64)
		}); ok {
			_, workerRevision := owner.RetainedApprovalState()
			combined += workerRevision
		}
		if s.chat != nil {
			s.reconcileTaskStartCards()
			combined += s.chat.Revision()
		}
		if controlNotices != nil && s.chat == nil {
			_, noticeRevision := controlNotices()
			combined += noticeRevision
		}
		if combined == revision && s.observationCurrent(epoch) {
			return true
		}
	}
	return false
}

func (s *Service) reconcileTaskStartCards() {
	if receipts, ok := s.workerTaskView().(interface{ WorkerStartOutcome(string) string }); ok {
		s.chat.ReconcileTaskStarts(receipts.WorkerStartOutcome)
	}
}

func (s *Service) ChatSnapshot(revision uint64, botStatus string, processEpoch string) api.ChatUpdate {
	var workerStatuses map[string]string
	var workerRevision uint64
	if worker, ok := s.workerTaskView().(interface {
		WorkerChatStatuses() (map[string]string, uint64)
	}); ok {
		workerStatuses, workerRevision = worker.WorkerChatStatuses()
	}
	if s.snapshotUnchanged(revision, botStatus, processEpoch, workerRevision) {
		return api.ChatUpdate{}
	}
	v := s.snapshot(false, true)
	v.WorkerStatuses = workerStatuses
	v.Revision += workerRevision
	// An unresolved original receipt can require a read even when no visible
	// state changed. That read must not cause a React update.
	if processEpoch == v.ProcessEpoch && revision != 0 && v.Revision == revision && v.BotStatus == botStatus {
		return api.ChatUpdate{}
	}
	items := make([]api.Item, 0)
	for _, item := range v.Items {
		item = presentInlineChatLinks(s.presentChatAttachments(item))
		if item.Kind == "user" && item.QuestionReply == nil {
			if item.RemoteCommand != nil && *item.RemoteCommand || item.RemoteCommand == nil && s.legacyRemoteCommand != nil && s.legacyRemoteCommand(item) {
				continue
			}
		}
		if item.Kind == "user" || item.Kind == "assistant" || item.Kind == "controlNotice" || item.Kind == "approvalNotice" || item.HasToolResult() {
			item.Details = ""
			items = append(items, item)
		}
	}
	// The local IM keeps the display order independent of Runtime item order and
	// approval authority. Legacy receipts have no time, so keep them ahead of
	// newer chat instead of appending them after today's reply.
	slices.SortStableFunc(items, func(a, b api.Item) int {
		if a.SeenAt == 0 && b.SeenAt == 0 && a.Kind != b.Kind {
			if a.Kind == "controlNotice" {
				return -1
			}
			if b.Kind == "controlNotice" {
				return 1
			}
		}
		return cmp.Compare(a.SeenAt, b.SeenAt)
	})
	v.Items = positionChatResults(items)
	return api.ChatUpdate{Changed: true, Snapshot: v}
}
func (s *Service) SetControlNotices(source func() ([]api.Item, uint64)) {
	s.mu.Lock()
	s.controlNotices = source
	s.mu.Unlock()
}
func (s *Service) ConfigureChat(path string) {
	s.chat = chatlog.Open(path)
	s.workerInteractionLog = chatlog.Open(path + ".workers")
}

func (s *Service) StartBotHistoryArchive(dataRoot string) {
	if s.chat != nil {
		s.chat.StartHistoryArchive(dataRoot, s.nonConversationItem)
	}
}

func (s *Service) WaitForBotHistoryArchiveStartup(ctx context.Context) error {
	if s.chat == nil {
		return errors.New("Bot history archive is not configured")
	}
	return s.chat.WaitForArchiveStartup(ctx)
}

func (s *Service) BotConversationActivity(ctx context.Context, request, owner string, cutoff time.Time) (chatlog.Activity, error) {
	if s.chat == nil {
		return chatlog.Activity{}, nil
	}
	return s.chat.ConversationActivity(ctx, request, owner, cutoff, s.nonConversationItem)
}

func (s *Service) nonConversationItem(item api.Item) bool {
	return item.Kind == "approvalNotice" || item.Kind == "user" && item.RemoteCommand == nil &&
		s.legacyRemoteCommand != nil && s.legacyRemoteCommand(item)
}

func (s *Service) ConfigureLegacyRemoteCommand(classify func(api.Item) bool) {
	s.legacyRemoteCommand = classify
}

func (s *Service) SetResidentEngines(engines func() []api.Engine) {
	s.residentEngines = engines
}

func (s *Service) ObserveChat(v api.Snapshot) {
	if s.chat != nil {
		items := make([]api.Item, 0, len(v.Items))
		for _, item := range v.Items {
			items = append(items, s.observeChatItem(chatSnapshotOwner(v), item))
		}
		s.chat.Observe(items)
		if len(v.ChatLinkRepairs) > 0 {
			repairs := make([]api.Item, 0, len(v.ChatLinkRepairs))
			for _, item := range v.ChatLinkRepairs {
				repairs = append(repairs, s.observeChatItem(chatSnapshotOwner(v), item))
			}
			s.chat.RepairAssistantLinks(repairs)
		}
	}
}

// The original controller supplies the receipt; this only updates the IM display.
func (s *Service) ResolveQuestionReply(request, binding, outcome string) {
	if s.chat != nil {
		s.chat.ResolveQuestionReply(request, binding, outcome)
	}
}

func (s *Service) LoadEarlier(ctx context.Context) error {
	if s.chat != nil {
		return s.chat.LoadEarlier(ctx)
	}
	if source, ok := s.currentEngine().(api.HistorySource); ok {
		return source.LoadEarlier(ctx)
	}
	return errors.New("当前接入暂不支持读取更早消息")
}
func (s *Service) Connect(ctx context.Context) error {
	return s.connect(ctx, "", false)
}

// Reconnect is the explicit desktop recovery action. Automatic/setup Connect
// must never retire an unavailable original owner. Capture its current native
// fence here so a concurrent runtime change cannot recover a different owner.
func (s *Service) Reconnect(ctx context.Context) error {
	state := s.RecoveryState()
	if state.Manual {
		return s.RecoverIfCurrent(ctx, state.Fence)
	}
	return s.connect(ctx, "", true) // Shares the flight; never grants lost-owner recovery.
}

// RecoveryState is a host-only view of the current Runtime owner. Its fence
// changes on native reconnect and on every manual admission attempt.
func (s *Service) RecoveryState() api.RecoveryState {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	return s.recoveryStateLocked()
}

func (s *Service) recoveryStateLocked() api.RecoveryState {
	state, _ := s.recoveryStateWithNativeLocked()
	return state
}

func (s *Service) recoveryStateWithNativeLocked() (api.RecoveryState, string) {
	engine, epoch := s.engineObservation()
	source, ok := engine.(api.RecoverySource)
	if !ok {
		return api.RecoveryState{}, ""
	}
	state := source.RecoveryState()
	if state.Fence == "" {
		return api.RecoveryState{}, ""
	}
	nativeFence := state.Fence
	state.Fence = fmt.Sprintf("%s:%d", state.Fence, s.recoveryGeneration)
	if s.recoveries[epoch] != nil {
		state.InProgress = true
		state.Manual = false
	}
	return state, nativeFence
}

// RecoverIfCurrent applies one manually selected original-owner recovery.
// Stale channel buttons cannot turn a newer Runtime generation into an action.
func (s *Service) RecoverIfCurrent(ctx context.Context, fence string) error {
	if fence == "" {
		return errors.New("recovery_target_changed")
	}
	return s.connect(ctx, fence, true)
}

func (s *Service) connect(ctx context.Context, fence string, retryObservations bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, stop := context.WithTimeout(ctx, 35*time.Second)
	defer stop()
	if err := lockwait.RLock(ctx, &s.admission); err != nil {
		return err
	}
	engine, epoch := s.engineObservation()
	blocked := s.restarting || s.setupRequired
	s.admission.RUnlock()
	if blocked {
		return errors.New("请先完成运行时设置")
	}
	if err := s.checkRecoveryConfiguration(ctx); err != nil {
		return err
	}
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	request := &recoveryFlight{done: make(chan struct{}), cancel: cancel, retryObservations: retryObservations}
	flight, err := s.admitRecovery(ctx, epoch, fence, request)
	if err != nil {
		return err
	}
	if flight != request {
		select {
		case <-flight.done:
			return flight.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	err = connectOriginal(workCtx, engine, fence)
	s.recoveryMu.Lock()
	if err == nil && s.recoveries != nil && flight.retryObservations {
		// Renew existing observers only for an explicit recovery action, within
		// the same admission/flight. Routine Ensure/Connect stays idempotent.
		if observer, ok := engine.(interface{ RetryObservations() }); ok {
			observer.RetryObservations()
		}
	}
	flight.err = err
	delete(s.recoveries, epoch)
	close(flight.done)
	s.recoveryMu.Unlock()
	return err
}

func (s *Service) checkRecoveryConfiguration(ctx context.Context) error {
	if err := lockwait.Lock(ctx, &s.configurationMu); err != nil {
		return err
	}
	configErr := s.runtimeLoadError
	if configErr != nil {
		_, exists := os.Stat(s.runtimeFile)
		if restored, err := LoadRuntimeSettings(s.runtimeFile, s.runtimeSettings.Runtime); exists == nil && err == nil && restored == s.runtimeSettings {
			s.runtimeLoadError, configErr = nil, nil
		}
	}
	s.configurationMu.Unlock()
	return configErr
}

// Configuration may have blocked across a restart, shutdown or route change.
// Revalidate while publishing the flight. Neither waiters nor native I/O
// hold admission, and shutdown can still cancel a superseded owner's flight.
func (s *Service) admitRecovery(ctx context.Context, epoch, fence string, request *recoveryFlight) (*recoveryFlight, error) {
	if err := lockwait.RLock(ctx, &s.admission); err != nil {
		return nil, err
	}
	defer s.admission.RUnlock()
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	if s.restarting || s.setupRequired || s.recoveries == nil || !s.observationCurrent(epoch) {
		return nil, errors.New("recovery_target_changed")
	}
	state := s.recoveryStateLocked()
	if fence != "" && (!state.Manual || state.Fence != fence) {
		return nil, errors.New("recovery_target_changed")
	}
	if state.Automatic {
		return nil, errors.New("automatic_recovery_in_progress")
	}
	if flight := s.recoveries[epoch]; flight != nil {
		flight.retryObservations = flight.retryObservations || request.retryObservations
		return flight, nil
	}
	s.recoveries[epoch] = request
	s.recoveryGeneration++
	return request, nil
}

func connectOriginal(ctx context.Context, engine api.Engine, fence string) error {
	if recovery, ok := engine.(interface {
		RecoverUnavailableOwner(context.Context) (bool, error)
	}); ok && fence != "" {
		if handled, err := recovery.RecoverUnavailableOwner(ctx); handled {
			return err
		}
	}
	return engine.Connect(ctx)
}

func (s *Service) OpenConnectionHelp() error {
	return s.OpenMessageLink(s.ProviderInfo().HelpURL)
}
func (s *Service) ProviderInfo() api.ProviderInfo {
	if provider, ok := s.currentEngine().(api.Provider); ok {
		return provider.ProviderInfo()
	}
	return api.ProviderInfo{}
}
func (s *Service) OpenMessageLink(value string) error {
	u, err := url.Parse(value)
	if err != nil || len(value) > 16*1024 || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || s.openURL == nil {
		return errors.New("此链接无法直接打开")
	}
	return s.openURL(u.String())
}
func (s *Service) Submit(ctx context.Context, input api.Submission) (api.Receipt, error) {
	return s.submitChat(ctx, input, true, "", nil)
}

// SubmitWithLocalImageQuote adds the native desktop's message-scoped handle resolver.
func SubmitWithLocalImageQuote(ctx context.Context, s *Service, input api.Submission, resolve func(api.Item, string) (api.InputFile, error)) (api.Receipt, error) {
	return s.submitChat(ctx, input, true, "", resolve)
}

// SubmitChatAnswers shares ordinary user admission and transcript delivery.
// These answers originate outside the composer and own none of its draft state.
func (s *Service) SubmitChatAnswers(ctx context.Context, id, text, source string) (api.Receipt, error) {
	input := api.Submission{ID: id, Text: text}
	if source == "" {
		return originalChatRefusal(id), nil
	}
	receipt, err := s.submitChat(ctx, input, false, source, nil)
	if errors.Is(err, api.ErrRecoveryPending) {
		return api.Receipt{ID: id, Outcome: "rejected"}, nil
	}
	if receipt.ID == id && (receipt.Outcome == "accepted" || receipt.Outcome == "rejected") {
		return receipt, nil
	}
	return receipt, err
}

func (s *Service) submitChat(ctx context.Context, input api.Submission, fromComposer bool, source string, resolveLocalQuote func(api.Item, string) (api.InputFile, error)) (api.Receipt, error) {
	input.Quoted = api.BoundQuote(input.Quoted)
	if fromComposer && input.Quoted != nil {
		source = input.Quoted.LocalID
	}
	if source == "" {
		defer s.beginUserActivity()()
	} else {
		defer s.beginInteraction()()
	}
	s.mu.Lock()
	commandHandler := s.commandHandler
	draftRevision := s.draft.Revision
	s.mu.Unlock()
	// An explicit command in the new body stays a command. Quoted text is only
	// model context and is never parsed as a decision.
	if fromComposer && commandHandler != nil && len(input.FileIDs) == 0 && len(input.ReferenceIDs) == 0 {
		if receipt, handled, err := commandHandler(ctx, input); handled {
			if err == nil && receipt.Outcome == "accepted" {
				s.clearDraftAtRevision(input, draftRevision)
			}
			return receipt, err
		}
	}
	s.admission.RLock()
	routeLocked := true
	defer func() {
		if routeLocked {
			s.admission.RUnlock()
		}
	}()
	if s.restarting || s.setupRequired {
		return api.Receipt{ID: input.ID, Outcome: "rejected"}, nil
	}

	target := s.currentEngine()
	submit := s.submit
	var quotedItem api.Item
	if source != "" {
		if prior := s.chatReceipt(ctx, input.ID); prior.ID != "" {
			return prior, nil
		}
		item, err := s.chatActionOwner(ctx, source, !fromComposer)
		if err != nil {
			return originalChatRefusal(input.ID), nil
		}
		input.SystemOwner = item.ChatOwner
		target, err = s.originalResident(&input)
		if err != nil {
			return originalChatRefusal(input.ID), nil
		}
		quotedItem = item
		submit = func(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
			return s.submitOriginal(ctx, target, in, files)
		}
	}

	ctx, slot, prior := reserveSteer(ctx, target, input)
	if prior.ID != "" {
		return prior, nil
	}
	if slot != nil {
		defer slot.Release()
	}
	s.mu.Lock()
	_, readsNativeReceipt := target.(api.SubmissionReceiptReader)
	journalsDraft := fromComposer && (len(input.FileIDs) > 0 || readsNativeReceipt && s.draftFile != "")
	blocked := s.draftSend != nil && (journalsDraft || s.draftSend.ID == input.ID)
	s.mu.Unlock()
	if blocked && slot == nil {
		return api.Receipt{ID: input.ID, Outcome: "rejected", Message: "请先核对上一条消息的发送结果"}, nil
	}

	if fromComposer && len(input.FileIDs) > 0 && slot != nil {
		if !s.reserveFiles(input.FileIDs) {
			return api.Receipt{ID: input.ID, Outcome: "rejected"}, nil
		}
		defer s.releaseFiles(input.FileIDs)
	}
	var quotedFile api.InputFile
	if source != "" && input.Quoted != nil && input.Quoted.ImageID != "" {
		if resolveLocalQuote == nil {
			resolveLocalQuote = s.quotedMediaFile
		}
		var err error
		quotedFile, err = resolveLocalQuote(quotedItem, input.Quoted.ImageID)
		if err != nil {
			return originalChatRefusal(input.ID), nil
		}
	}
	var files []api.InputFile
	if fromComposer && s.files != nil {
		var err error
		files, err = s.files(input.FileIDs)
		if err != nil {
			return api.Receipt{ID: input.ID, Outcome: "rejected", Message: err.Error()}, nil
		}
	} else if fromComposer && len(input.FileIDs) != 0 {
		return api.Receipt{ID: input.ID, Outcome: "rejected"}, nil
	}
	projected, err := s.resolvePluginReferences(ctx, target, input)
	if err != nil {
		return api.Receipt{ID: input.ID, Outcome: "rejected", Message: err.Error()}, nil
	}
	projected, files, err = s.retainWorkerInputs(ctx, projected, files)
	if err != nil {
		return api.Receipt{ID: input.ID, Outcome: "rejected", Message: "附件暂不可用，消息未发送；请检查文件后重试。"}, nil
	}
	// Publish the exact prepared selection before exposing the queued row.
	// The composer can start another draft as soon as it sees that row.
	if fromComposer && slot != nil && len(input.FileIDs) != 0 {
		s.mu.Lock()
		pin := s.pinDraftFiles
		s.mu.Unlock()
		if pin != nil {
			if err := pin(input.ID, input.FileIDs, files); err != nil {
				return api.Receipt{ID: input.ID, Outcome: "rejected", Message: err.Error()}, nil
			}
		}
	}
	if err := s.retainMessageMedia(projected, files); err != nil {
		return api.Receipt{ID: input.ID, Outcome: "rejected", Message: "图片预览存储暂不可用，消息未发送"}, nil
	}
	if slot != nil {
		var stopped api.Receipt
		ctx, stopped = s.waitSteer(ctx, slot, input, files)
		if stopped.ID != "" {
			return stopped, nil
		}
		if journalsDraft {
			// The preceding call may have returned unknown. Read its exact
			// receipt again after the queue has reconciled the native operation.
			s.Draft()
		}
	}
	if journalsDraft {
		if err := s.reserveDraftSend(ctx, input, draftRevision); err != nil {
			if slot != nil {
				s.discardOutgoing(input.ID)
			} else {
				s.messageMedia.Resolve(input.ID)
			}
			return api.Receipt{ID: input.ID, Outcome: "rejected", Message: err.Error()}, nil
		}
	}
	s.mu.Lock()
	if fromComposer && !journalsDraft {
		s.quotedDraftReceipt = api.Receipt{}
		s.pendingDraft = &input
		s.pendingDraftRevision = s.draft.Revision
	}
	s.mu.Unlock()
	staged := slot != nil || s.stageOutgoing(projected, files)
	if !staged && source != "" {
		if journalsDraft {
			s.finishDraftDispatch(api.Receipt{ID: input.ID, Outcome: "unknown"})
		}
		return api.Receipt{ID: input.ID, Outcome: "unknown"}, nil
	}
	if source != "" {
		// The target and native fence are fixed. Its response must not delay a
		// selection change or another user input to the newly selected Session.
		s.admission.RUnlock()
		routeLocked = false
	}
	if fromComposer {
		ctx = replyroute.FromLocal(ctx)
	}
	// The quoted image is context for the native turn. The outgoing bubble and
	// draft still distinguish it from the user's newly uploaded attachments.
	nativeFiles := files
	if quotedFile.Path != "" {
		nativeFiles = append(slices.Clone(files), quotedFile)
		if len(projected.AttachmentOffsets) > 0 {
			projected.AttachmentOffsets = append(slices.Clone(projected.AttachmentOffsets), len(projected.Text))
		}
	}
	projected.Foreground = fromComposer && input.Foreground && source == "" && s.PredictionsEnabled()
	receipt, err := submit(ctx, projected, nativeFiles)
	if source != "" && receipt.ID == "" && !errors.Is(err, api.ErrRecoveryPending) {
		receipt = api.Receipt{ID: input.ID, Outcome: "unknown"}
	}
	refusedBeforeDispatch := errors.Is(err, api.ErrRecoveryPending) && receipt.Outcome != "unknown" && receipt.Outcome != "accepted"
	if refusedBeforeDispatch || source != "" && receipt.Outcome == "rejected" && receipt.Deferred {
		s.discardOutgoing(input.ID)
		if journalsDraft {
			s.finishDraftDispatch(api.Receipt{ID: input.ID, Outcome: "rejected"})
		} else if fromComposer {
			s.mu.Lock()
			if s.pendingDraft != nil && s.pendingDraft.ID == input.ID {
				s.pendingDraft = nil
			}
			s.mu.Unlock()
		}
		if source != "" {
			return originalChatRefusal(input.ID), nil
		}
		return api.Receipt{ID: input.ID, Outcome: "rejected", Deferred: true}, nil
	}
	// The desktop bridge drops the receipt on error. Only an explicit refusal
	// for this request can settle a diagnostic error as unsent.
	if fromComposer && err != nil && input.ID != "" && receipt.ID == input.ID && receipt.Outcome == "rejected" {
		receipt.Message = ""
		err = nil
	}
	s.settleOutgoing(input, files, receipt, staged)
	if journalsDraft {
		original := receipt
		if receipt.ID != input.ID {
			original = api.Receipt{ID: input.ID, Outcome: "unknown"}
		}
		s.finishDraftDispatch(original)
		return receipt, err
	}
	if fromComposer && receipt.Outcome == "accepted" {
		s.mu.Lock()
		pending := s.pendingDraft
		revision := s.pendingDraftRevision
		if pending != nil && pending.ID == input.ID {
			s.pendingDraft = nil
		} else {
			pending = nil
		}
		s.mu.Unlock()
		if pending != nil {
			if s.consumeFiles != nil {
				s.consumeFiles(pending.FileIDs)
			}
			s.clearDraftAtRevision(*pending, revision)
		}
	}
	return receipt, err
}

func (s *Service) SetCommandHandler(handler func(context.Context, api.Submission) (api.Receipt, bool, error)) {
	s.mu.Lock()
	s.commandHandler = handler
	s.mu.Unlock()
}

// AnswerQuestion is the desktop's direct control entry. The shared text
// controller still owns the short reference, original request and receipt.
func (s *Service) AnswerQuestion(ctx context.Context, shortID, binding, value, requestID string) string {
	defer s.beginInteraction()()
	s.mu.Lock()
	answer := s.questionAnswerer
	s.mu.Unlock()
	if answer == nil || requestID == "" || shortID == "" || binding == "" {
		return "问题暂不可用。"
	}
	return answer(ctx, shortID, binding, value, requestID)
}
func (s *Service) SetQuestionAnswerer(answer func(context.Context, string, string, string, string) string) {
	s.mu.Lock()
	s.questionAnswerer = answer
	s.mu.Unlock()
}
func (s *Service) SetUserSubmitter(f func(context.Context, api.Submission, []api.InputFile) (api.Receipt, error)) {
	s.mu.Lock()
	s.submitUser = f
	s.mu.Unlock()
}

// Observe human ingress before file preparation, command handling or native
// locks. Worker reports use their existing delivery path, without this observer.
func (s *Service) SetUserActivityObserver(f func() func()) {
	s.mu.Lock()
	s.userActivity = f
	s.mu.Unlock()
}

func (s *Service) SetInteractionObserver(f func()) {
	s.mu.Lock()
	s.interaction = f
	s.mu.Unlock()
}

func (s *Service) recordInteraction() {
	s.mu.Lock()
	f := s.interaction
	s.mu.Unlock()
	if f != nil {
		f()
	}
}

func (s *Service) beginInteraction() func() {
	done := s.beginUserActivity()
	s.recordInteraction()
	return done
}

func (s *Service) beginUserActivity() func() {
	s.mu.Lock()
	begin := s.userActivity
	s.mu.Unlock()
	if begin != nil {
		return begin()
	}
	return func() {}
}
func (s *Service) submit(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
	s.mu.Lock()
	submit := s.submitUser
	s.mu.Unlock()
	if submit == nil {
		target := s.currentEngine()
		submit = func(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
			return s.replyRoutes.Submit(ctx, target, in, files)
		}
	}
	return s.submitAndObserve(ctx, submit, in, files)
}

func (s *Service) submitAndObserve(ctx context.Context, submit chatSubmitter, in api.Submission, files []api.InputFile) (api.Receipt, error) {
	s.mu.Lock()
	observer := s.submissionObserver
	s.mu.Unlock()
	receipt, err := submit(ctx, in, files)
	if observer != nil && receipt.Outcome == "accepted" && !receipt.Replayed {
		observer(in, files, receipt)
	}
	return receipt, err
}
func (s *Service) SetInterruptObserver(f func()) { s.mu.Lock(); s.beforeInterrupt = f; s.mu.Unlock() }
func (s *Service) Interrupt(ctx context.Context) error {
	defer s.beginInteraction()()
	s.mu.Lock()
	stop := s.beforeInterrupt
	s.mu.Unlock()
	if stop != nil {
		stop()
	}
	return s.currentEngine().Interrupt(ctx)
}
func (s *Service) Decide(ctx context.Context, d api.Decision) error {
	defer s.beginInteraction()()
	return s.decide(ctx, d, false)
}

// DecideWorkerApproval is the Bot-only route after the resident has validated
// task ownership and the offered choice. It stays outside the renderer contract.
func DecideWorkerApproval(ctx context.Context, s *Service, d api.Decision) error {
	return s.decide(ctx, d, true)
}

func (s *Service) decide(ctx context.Context, d api.Decision, workerRoute bool) error {
	s.admission.RLock()
	release := sync.OnceFunc(s.admission.RUnlock)
	defer release()
	if s.restarting {
		// No owner has seen this decision. The channel can safely release its
		// local claim and keep the original approval available after rollback.
		return api.DecisionValidationError{Message: "应用正在更新，请稍后再提交"}
	}
	ctx = api.WithDecisionAdmissionRelease(ctx, release)
	owner := s.workerInteractionOwner()
	engine := s.currentEngine()
	if !workerRoute {
		var retained []api.Approval
		if source, ok := owner.(interface {
			RetainedApprovalState() ([]api.Approval, uint64)
		}); ok {
			retained, _ = source.RetainedApprovalState()
		}
		if RemoteWorkApproval(s, d.ID) || !pendingConversationRequest(d.ID, engine.Snapshot().Approvals, retained) {
			return api.DecisionValidationError{Message: "请核对原来的待处理请求"}
		}
	}
	if target, ok := owner.(interface {
		DecideRetainedApproval(context.Context, api.Decision) (bool, error)
	}); ok {
		if handled, err := target.DecideRetainedApproval(ctx, d); handled {
			return err
		}
	}
	return engine.Decide(ctx, d)
}

// Missing observations during recovery are not evidence of user authority.
// The original adapter still checks the target and choice at dispatch.
func pendingConversationRequest(id string, sources ...[]api.Approval) bool {
	found := false
	for _, approvals := range sources {
		for _, a := range approvals {
			if a.ID != id {
				continue
			}
			// Host workspace trust and legacy resident cards have no Owner.
			if found || a.Owner != "" && a.Owner != "conversation" || a.HistoryOnly || a.Status != "pending" {
				return false
			}
			found = true
		}
	}
	return id != "" && found
}

func (s *Service) Login(ctx context.Context) error {
	auth, ok := s.currentEngine().(api.Authenticator)
	if !ok {
		return errors.New("当前后端不支持在此登录")
	}
	u, err := auth.Login(ctx)
	if err != nil {
		return err
	}
	return s.openURL(u)
}
func (s *Service) CancelLogin(ctx context.Context) error {
	if auth, ok := s.currentEngine().(api.Authenticator); ok {
		return auth.CancelLogin(ctx)
	}
	return errors.New("当前后端没有登录流程")
}
func (s *Service) RevealArtifact(id string) error {
	value, err := ResolveRemoteArtifactCopy(s, id)
	if err != nil {
		return err
	}
	return s.reveal(value.Path)
}

// ApprovalURL resolves a destination for the authenticated Web navigation route
// and the native opener. Keep raw destinations off the Wails method set.
func ApprovalURL(s *Service, id string) (string, error) {
	if owner, ok := s.workerInteractionOwner().(interface {
		RetainedApprovalURL(string) (string, bool, error)
	}); ok {
		if url, handled, err := owner.RetainedApprovalURL(id); err != nil {
			return "", err
		} else if handled {
			return url, nil
		}
	}
	navigator, ok := s.currentEngine().(api.ApprovalNavigator)
	if !ok {
		return "", errors.New("当前后端不支持打开外部审批")
	}
	target, err := navigator.ApprovalURL(id)
	if err != nil {
		return "", err
	}
	return target, nil
}
func (s *Service) OpenApprovalURL(id string) error {
	u, err := ApprovalURL(s, id)
	if err != nil {
		return err
	}
	return s.openURL(u)
}
func (s *Service) Shutdown() error {
	return s.shutdown(false)
}

func (s *Service) ComposerSnapshot() api.Snapshot {
	engine, epoch := s.engineObservation()
	if source, ok := engine.(api.ComposerSource); ok {
		return s.decorate(source.ComposerSnapshot(), epoch)
	}
	return s.Snapshot()
}

// RuntimeDefaultModel is a read-only display hint, independent of Bot/Worker
// overrides. Unknown defaults stay null and never cause configuration writes.
func (s *Service) RuntimeDefaultModel() *api.WorkExecutionSettings {
	provider, ok := s.currentEngine().(interface {
		RuntimeDefault(context.Context) (api.WorkExecutionSettings, error)
	})
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	v, err := provider.RuntimeDefault(ctx)
	if err != nil || v.Model == "" {
		return nil
	}
	return &v
}

func (s *Service) SetChatQuestions(read func() []api.QuestionCard) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chatQuestions = read
}
func (s *Service) SetQuestionLifecycle(project func([]api.Item) ([]api.Item, uint64), revision func() uint64, dismiss func(context.Context, string, string, string) string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.questionProjector, s.questionRevision, s.questionDismisser = project, revision, dismiss
}
func (s *Service) SetQuestionReceiptReader(read func(string, string, string) string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.questionReceiptReader = read
}

func (s *Service) ReadQuestionReceipt(shortID, binding, receiptKey string) string {
	s.mu.Lock()
	read := s.questionReceiptReader
	s.mu.Unlock()
	if read == nil || shortID == "" || binding == "" {
		return ""
	}
	return read(shortID, binding, receiptKey)
}

func (s *Service) DismissQuestion(ctx context.Context, shortID, binding, requestID string) string {
	defer s.beginInteraction()()
	s.mu.Lock()
	dismiss := s.questionDismisser
	s.mu.Unlock()
	if dismiss == nil || shortID == "" || binding == "" || requestID == "" {
		return "问题暂不可用。"
	}
	return dismiss(ctx, requestID, shortID, binding)
}
