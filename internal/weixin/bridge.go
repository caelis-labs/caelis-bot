package weixin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
	"github.com/caelis-labs/caelis-bot/internal/secretstore"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	qrcode "github.com/skip2/go-qrcode"
)

type Host struct {
	ReplyRoutes *replyroute.Store
	Cards       *textchannel.CardProjector
	Diagnostics *diagnosticlog.Logger
	Snapshot    func() api.Snapshot
	WorkStates  func() []api.WorkState // existing Worker authority; never infer activity from chat chips
	Now         func() time.Time       // injectable scheduler clock
	Recovery    func() api.RecoveryState
	Interrupt   func(context.Context) error
	Artifact    func(string) (string, error)
	Submit      func(context.Context, api.Submission, []api.InputFile) (api.Receipt, error)
	TextControl *textchannel.Store
	RecordInput func(textchannel.Inbound, bool)
}
type Status struct {
	RemovalTarget  string `json:"removalTarget,omitempty"`
	RemovalID      string `json:"removalId,omitempty"`
	Enabled        bool   `json:"enabled"`
	Paired         bool   `json:"paired"`
	Phase          string `json:"phase"`
	Owner          string `json:"owner"`
	Bot            string `json:"bot"`
	Issue          string `json:"issue"`
	QRImage        string `json:"qrImage"`
	ExpiresAt      int64  `json:"expiresAt"`
	ConfirmationID string `json:"confirmationId,omitempty"`
}
type inbound struct {
	ID           string         `json:"id"`
	Text         string         `json:"text"`
	ContextToken string         `json:"contextToken"`
	Secret       bool           `json:"secret,omitempty"` // body is held only in memory
	PromptID     string         `json:"promptId,omitempty"`
	Media        []inboundMedia `json:"media,omitempty"`
	MediaIssue   string         `json:"mediaIssue,omitempty"`
}

func (in inbound) hasMedia() bool { return len(in.Media) != 0 || in.MediaIssue != "" }
func (in inbound) isControl() bool {
	return in.Secret || !in.hasMedia() && textchannel.IsCommand(in.Text)
}

type outbound struct {
	State        string `json:"state"`
	ArtifactID   string `json:"artifactId,omitempty"` // owned Host handle; never a path
	FileTurnKey  string `json:"fileTurnKey,omitempty"`
	FileName     string `json:"fileName,omitempty"`
	FileInputID  string `json:"fileInputId,omitempty"` // preparation belongs to this send window
	ClientID     string `json:"clientId,omitempty"`
	ContextToken string `json:"contextToken,omitempty"`
	Reason       string `json:"reason,omitempty"`
	ErrorClass   string `json:"errorClass,omitempty"`
	Ret          *int   `json:"ret,omitempty"`
	ErrCode      *int   `json:"errcode,omitempty"`
	Bytes        int    `json:"bytes,omitempty"`
	Units        int    `json:"units,omitempty"`
	InputAgeSec  int64  `json:"inputAgeSec,omitempty"`
	WindowUsed   int    `json:"windowUsed,omitempty"`
	Digest       string `json:"digest,omitempty"`
	MessageID    string `json:"messageId,omitempty"`
	Attempts     int    `json:"attempts,omitempty"`
	NextRetryAt  int64  `json:"nextRetryAt,omitempty"`

	QuestionBinding string `json:"questionBinding,omitempty"` // native identity for a recycled short question number
}
type sendWindow struct {
	OwnerID      string `json:"ownerId,omitempty"`
	InputID      string `json:"inputId,omitempty"`
	ContextToken string `json:"contextToken,omitempty"`
	InputAt      int64  `json:"inputAt,omitempty"`
	Used         int    `json:"used,omitempty"`
	ProgressUsed int    `json:"progressUsed,omitempty"`
	Exhausted    bool   `json:"exhausted,omitempty"`
	Replied      bool   `json:"replied,omitempty"`
	Recover      bool   `json:"recover,omitempty"`
}
type pendingProgress struct {
	InputID string `json:"inputId,omitempty"`
	ID      string `json:"id"`
	TurnKey string `json:"turnKey"`
	Text    string `json:"text"`
}
type document struct {
	RemovalID        string              `json:"removalId,omitempty"`
	Binding          string              `json:"binding,omitempty"`
	Delivery         deliverySchedule    `json:"delivery,omitempty"`
	Version          int                 `json:"version"`
	Enabled          bool                `json:"enabled"`
	BotID            string              `json:"botId"`
	OwnerID          string              `json:"ownerId"`
	BaseURL          string              `json:"baseURL"`
	Cursor           string              `json:"cursor"`
	HasInput         bool                `json:"hasInput"`
	AcceptedInputID  string              `json:"acceptedInputId,omitempty"` // actual last accepted submit, independent of the newest receive window
	ContextToken     string              `json:"contextToken,omitempty"`
	Window           sendWindow          `json:"window,omitempty"`
	PendingFinal     string              `json:"pendingFinal,omitempty"`
	Progress         []pendingProgress   `json:"progress,omitempty"`
	ProgressBatch    []string            `json:"progressBatch,omitempty"`
	FinalProgressFor string              `json:"finalProgressFor,omitempty"`
	FinalProgressIDs []string            `json:"finalProgressIds,omitempty"`
	ObservedTurn     string              `json:"observedTurn,omitempty"`
	Missed           int                 `json:"missed,omitempty"`
	TurnPhases       map[string]string   `json:"turnPhases,omitempty"`
	TurnOrder        []string            `json:"turnOrder,omitempty"`
	PauseUntil       int64               `json:"pauseUntil,omitempty"`
	Inbox            []inbound           `json:"inbox,omitempty"`
	Inputs           map[string]string   `json:"inputs"`
	Outputs          map[string]outbound `json:"outputs"`
	FileIssue        string              `json:"fileIssue,omitempty"`
	InboundIssue     string              `json:"inboundIssue,omitempty"`
	MirrorV2         bool                `json:"mirrorV2,omitempty"`
	LocalIMSeeded    bool                `json:"localImSeeded,omitempty"`
}
type Bridge struct {
	savedDigest, savedPath        string
	deliveryPayloadPath           string
	deliveryPayloads              map[string]bool
	deliveryPayloadDirConfirmed   bool
	deliveryMu                    sync.Mutex
	preparedFiles                 map[string]fileItem
	configMu                      sync.Mutex
	mu                            sync.Mutex
	path, account                 string
	host                          Host
	state                         document
	secrets                       secretstore.Store
	client                        *protocol
	issue, phase, qrImage, qrCode string
	verifyCh                      chan string
	pairGeneration                uint64
	expires                       time.Time
	candidate                     *qrResult
	confirmationID                string
	pairCancel                    context.CancelFunc
	cancel                        context.CancelFunc
	done                          chan struct{}
	closed                        bool
	updating                      bool
	fileWait                      sync.WaitGroup
	loadErr                       bool
	secretInbox                   map[string]string
	fileWork                      map[string]bool
}

func emptyDocument() document {
	return document{Delivery: deliverySchedule{NotePolicy: 1}, Version: inlineCheckpointVersion, Inputs: map[string]string{}, Outputs: map[string]outbound{}, TurnPhases: map[string]string{}, MirrorV2: true, LocalIMSeeded: true}
}
func Open(root string, host Host) (*Bridge, error) {
	hash := sha256.Sum256([]byte(root))
	account := hex.EncodeToString(hash[:])
	b := &Bridge{path: filepath.Join(root, "weixin.json"), account: account, host: host, state: emptyDocument(), secretInbox: map[string]string{}, fileWork: map[string]bool{}, secrets: &secretstore.FileStore{Root: filepath.Join(root, "Credentials"), Namespace: "weixin", Legacy: secretstore.Functions{LoadFunc: loadSecret, DeleteFunc: deleteSecret}}}
	f, err := os.Open(b.path)
	if errors.Is(err, os.ErrNotExist) {
		return b, nil
	}
	if err != nil {
		b.issue = "storage"
		b.loadErr = true
		return b, err
	}
	defer f.Close()
	b.state.Delivery.NotePolicy = 0 // a document saved before the migration has no policy field
	dec := json.NewDecoder(io.LimitReader(f, weixinCheckpointLimit))
	if dec.Decode(&b.state) != nil || dec.Decode(new(any)) != io.EOF || (b.state.Version != inlineCheckpointVersion && b.state.Version != payloadCheckpointVersion) || b.state.Inputs == nil || b.state.Outputs == nil || b.loadDeliveryPayloads() != nil {
		b.state = emptyDocument()
		b.issue = "storage"
		b.loadErr = true
		return b, errors.New("weixin_state_unavailable")
	}
	if b.state.BotID != "" {
		if _, err := safeBase(b.state.BaseURL); err != nil {
			b.issue = "storage"
			b.loadErr = true
			return b, err
		}
	}

	if b.state.TurnPhases == nil {
		b.state.TurnPhases = map[string]string{}
	}

	b.migrateDeliveryNotes()
	if b.state.PauseUntil > time.Now().UnixMilli() {
		b.issue = "session_cooldown"
	} else if b.state.FileIssue != "" {
		b.issue = b.state.FileIssue
	}
	return b, nil
}
func (b *Bridge) saveLocked() error {
	// An admitted worker can still return while removal is joining the loops.
	if b.state.RemovalID != "" {
		return errors.New("storage")
	}
	if err := b.writeStateLocked(b.state); err != nil {
		return errors.New("storage")
	}
	return nil
}

func (b *Bridge) writeStateLocked(state document) error {
	if b.loadErr {
		return errors.New("storage")
	}
	// Idle scheduler polls must not fsync the same document repeatedly. Only
	// confirmed writes populate this cache; every changed intent/window still
	// crosses the existing durable write boundary before HTTP.
	encoded, payloads, err := encodeCheckpoint(state)
	if err != nil {
		b.issue = "storage"
		return err
	}
	digest := textDigest(string(encoded))
	if digest == b.savedDigest && b.path == b.savedPath {
		return nil
	}
	if err := b.writeCheckpoint(encoded, payloads); err != nil {
		b.savedDigest, b.savedPath = "", ""
		b.issue = "storage"
		return err
	}
	b.savedDigest, b.savedPath = digest, b.path
	if b.issue == "storage" {
		b.issue = ""
	}
	return nil
}
func mask(id string) string {
	if len(id) <= 8 {
		return "••••"
	}
	return id[:4] + "…" + id[len(id)-4:]
}
func (b *Bridge) Status() Status {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state.RemovalID != "" {
		// The checkpoint is visible while the old connection drains.
		issue := ""
		if b.issue == "storage" {
			issue = b.issue
		}
		return Status{RemovalID: b.state.RemovalID, Phase: "unconfigured", Owner: mask(""), Bot: mask(""), Issue: issue}
	}
	phase := b.phase
	confirmationID := ""
	if b.state.BotID != "" {
		if b.state.Enabled {
			phase = "connected"
		} else {
			phase = "paused"
		}
	}
	if phase == "" {
		phase = "unconfigured"
	}
	if b.issue == "auth_expired" || b.issue == "session_cooldown" {
		phase = "attention"
	}
	if (phase == "confirm" || b.qrCode != "") && !time.Now().Before(b.expires) {
		phase = "expired"
	}
	owner := b.state.OwnerID
	if phase == "confirm" && b.candidate != nil && !b.closed && !b.updating {
		owner = b.candidate.UserID
		confirmationID = b.confirmationID
	}
	issue := b.issue
	if issue == "" {
		issue = b.state.InboundIssue
	}
	return Status{RemovalTarget: b.removalTargetLocked(), Enabled: b.state.Enabled, Paired: b.state.BotID != "", Phase: phase, Owner: mask(owner), Bot: mask(b.state.BotID), Issue: issue, QRImage: b.qrImage, ExpiresAt: b.expires.UnixMilli(), ConfirmationID: confirmationID}
}
func (b *Bridge) StartPairing(ctx context.Context) (Status, error) {
	b.configMu.Lock()
	defer b.configMu.Unlock()
	b.mu.Lock()
	if b.closed || b.loadErr || b.state.BotID != "" {
		b.mu.Unlock()
		return b.Status(), errors.New("unavailable")
	}
	b.mu.Unlock()
	if err := b.finishForgetLocked(); err != nil {
		return b.Status(), err
	}
	b.mu.Lock()
	if b.pairCancel != nil {
		b.pairCancel()
	}
	b.pairGeneration++
	b.pairCancel = nil
	b.verifyCh = make(chan string, 1)
	b.candidate = nil
	b.confirmationID = ""
	b.qrCode = ""
	b.qrImage = ""
	b.phase = "pairing"
	b.issue = ""
	b.mu.Unlock()
	p, _ := newProtocol(defaultBase, "", nil)
	work, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	qr, err := p.qr(work)
	if err != nil {
		b.setIssue("network")
		return b.Status(), errors.New("network")
	}
	png, err := qrcode.Encode(qr.Content, qrcode.Medium, 280)
	if err != nil {
		b.setIssue("pairing_failed")
		return b.Status(), errors.New("pairing_failed")
	}
	pairCtx, cancel := context.WithCancel(context.Background())
	b.mu.Lock()
	b.qrCode = qr.Code
	b.qrImage = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	b.expires = time.Now().Add(5 * time.Minute)
	b.pairCancel = cancel
	verifyCh := b.verifyCh
	generation := b.pairGeneration
	b.mu.Unlock()
	go b.pollPair(pairCtx, p, qr.Code, verifyCh, generation)
	return b.Status(), nil
}
func (b *Bridge) pollPair(ctx context.Context, p *protocol, code string, verifyCh <-chan string, generation uint64) {
	verify := ""
	for ctx.Err() == nil {
		b.mu.Lock()
		if b.pairGeneration != generation {
			b.mu.Unlock()
			return
		}
		expires := b.expires
		b.mu.Unlock()
		if time.Now().After(expires) {
			b.mu.Lock()
			if b.pairGeneration == generation {
				b.phase = "expired"
				b.qrImage = ""
			}
			b.mu.Unlock()
			return
		}
		work, stop := context.WithTimeout(ctx, 38*time.Second)
		result, err := p.qrStatus(work, code, verify)
		verify = ""
		stop()
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, context.DeadlineExceeded) {
			continue
		}
		if err != nil {
			b.mu.Lock()
			if b.pairGeneration == generation {
				b.issue = "network"
			}
			b.mu.Unlock()
			sleep(ctx, 2*time.Second)
			continue
		}
		b.mu.Lock()
		if b.pairGeneration != generation {
			b.mu.Unlock()
			return
		}
		b.issue = ""
		switch result.Status {
		case "wait":
		case "scaned":
			b.phase = "scanned"
		case "need_verifycode":
			b.phase = "verify"
			b.mu.Unlock()
			select {
			case verify = <-verifyCh:
			case <-ctx.Done():
				return
			case <-time.After(time.Until(expires)):
				return
			}
			continue
		case "verify_code_blocked":
			b.phase = "blocked"
			b.mu.Unlock()
			return
		case "expired":
			b.phase = "expired"
			b.qrImage = ""
			b.mu.Unlock()
			return
		case "binded_redirect":
			b.phase = "bound_elsewhere"
			b.mu.Unlock()
			return
		case "scaned_but_redirect":
			base, err := safeBase("https://" + result.RedirectHost)
			if err != nil {
				b.issue = "untrusted_api_host"
				b.mu.Unlock()
				return
			}
			p.base = base
			b.phase = "scanned"
		case "confirmed":
			if result.BaseURL == "" {
				result.BaseURL = p.base
			}
			base, err := safeBase(result.BaseURL)
			if err != nil || result.Token == "" || result.BotID == "" || result.UserID == "" {
				b.issue = "pairing_failed"
				b.mu.Unlock()
				return
			}
			result.BaseURL = base
			b.candidate = &result
			b.confirmationID = rand.Text()
			b.phase = "confirm"
			b.qrImage = ""
			b.mu.Unlock()
			return
		default:
			b.issue = "pairing_failed"
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()
	}
}
func (b *Bridge) setIssue(issue string) { b.mu.Lock(); b.issue = issue; b.mu.Unlock() }
func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
func (b *Bridge) Verify(code string) (Status, error) {
	code = strings.TrimSpace(code)
	if len(code) < 3 || len(code) > 32 {
		return b.Status(), errors.New("invalid_verify_code")
	}
	b.mu.Lock()
	if b.phase != "verify" || b.candidate != nil {
		b.mu.Unlock()
		return b.Status(), errors.New("verification_unavailable")
	}
	b.phase = "scanned"
	select {
	case b.verifyCh <- code:
	default:
	}
	b.mu.Unlock()
	return b.Status(), nil
}
func (b *Bridge) Confirm(confirmationID string) (Status, error) {
	b.configMu.Lock()
	defer b.configMu.Unlock()
	b.mu.Lock()
	candidate := b.candidate
	if b.closed || b.updating || b.state.BotID != "" || b.state.RemovalID != "" || b.phase != "confirm" || candidate == nil ||
		!time.Now().Before(b.expires) || confirmationID == "" || confirmationID != b.confirmationID {
		b.mu.Unlock()
		return b.Status(), &api.ActionRejectedError{Code: "channel_pairing_changed"}
	}
	initial := b.host.Snapshot()
	state := emptyDocument()
	state.Enabled = true
	state.Binding = rand.Text()
	state.BotID = candidate.BotID
	state.OwnerID = candidate.UserID
	state.BaseURL = candidate.BaseURL
	for _, item := range initial.Items {
		if (item.Kind == "assistant" || item.Kind == "user") && item.ID != "" {
			state.Outputs["item:"+item.ID] = outbound{State: "skip"}
		}
	}
	for _, approval := range initial.Approvals {
		if approval.Status == "resolved" {
			state.Outputs["approval-result:"+approval.ID] = outbound{State: "skip"}
		}
	}
	if b.host.TextControl != nil {
		for _, notice := range b.host.TextControl.Notices() {
			state.Outputs["notice:"+notice.ID] = outbound{State: "skip"}
		}
	}
	// Make an existing cleared removal checkpoint durable before a new
	// credential could be mistaken for one that still needs cleanup.
	if err := b.saveLocked(); err != nil {
		b.mu.Unlock()
		return b.Status(), err
	}
	if err := b.secrets.Save(b.account, candidate.Token); err != nil {
		b.issue = "credential"
		b.mu.Unlock()
		return b.Status(), errors.New("credential")
	}
	previous := b.state
	b.state = state
	if err := b.saveLocked(); err != nil {
		b.state = previous
		_ = b.secrets.Delete(b.account)
		b.mu.Unlock()
		return b.Status(), err
	}
	b.candidate = nil
	b.confirmationID = ""
	b.qrCode = ""
	b.qrImage = ""
	b.phase = "connected"
	b.issue = ""
	b.mu.Unlock()
	b.startLocked()
	return b.Status(), nil
}
func (b *Bridge) Start() {
	b.configMu.Lock()
	defer b.configMu.Unlock()
	b.mu.Lock()
	canClean := !b.closed && !b.updating
	b.mu.Unlock()
	if canClean && b.finishForgetLocked() == nil {
		b.startLocked()
	}
}
func (b *Bridge) startLocked() {
	b.mu.Lock()
	if b.closed || b.updating || !b.state.Enabled || b.state.BotID == "" || b.cancel != nil || b.issue == "storage" {
		b.mu.Unlock()
		return
	}
	base := b.state.BaseURL
	b.mu.Unlock()
	token, err := b.secrets.Load(b.account)
	if err != nil {
		b.setIssue("credential")
		return
	}
	p, err := newProtocol(base, token, nil)
	if err != nil {
		b.setIssue("storage")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	b.mu.Lock()
	b.client = p
	b.cancel = cancel
	b.done = done
	b.mu.Unlock()
	go func() {
		b.mu.Lock()
		pauseUntil := b.state.PauseUntil
		b.mu.Unlock()
		if remaining := time.Until(time.UnixMilli(pauseUntil)); remaining > 0 {
			sleep(ctx, remaining)
		}
		if ctx.Err() != nil {
			close(done)
			return
		}
		work, stop := context.WithTimeout(ctx, 4*time.Second)
		_ = p.notify(work, true)
		stop()
		var wg sync.WaitGroup
		wg.Add(3)
		go func() { defer wg.Done(); b.receive(ctx, p) }()
		go func() { defer wg.Done(); b.process(ctx, p) }()
		go func() { defer wg.Done(); b.typing(ctx, p) }()
		wg.Wait()
		close(done)
	}()
}
func (b *Bridge) stopLocked() {
	b.mu.Lock()
	cancel, done, client := b.cancel, b.done, b.client
	b.cancel = nil
	b.done = nil
	b.client = nil
	b.pairGeneration++
	b.candidate = nil
	b.confirmationID = ""
	if b.phase == "confirm" {
		b.phase = "expired"
	}
	if b.pairCancel != nil {
		b.pairCancel()
		b.pairCancel = nil
	}
	b.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
		b.fileWait.Wait()
		work, stop := context.WithTimeout(context.Background(), 4*time.Second)
		_ = client.notify(work, false)
		stop()
	}
	b.mu.Lock()
	if !b.updating {
		b.secretInbox = map[string]string{} // a later resume asks the owner to re-enter secret answers
	}
	b.mu.Unlock()
}
func (b *Bridge) Pause() (Status, error) {
	b.configMu.Lock()
	defer b.configMu.Unlock()
	b.mu.Lock()
	paused, previousIssue := b.state, b.issue
	paused.Enabled = false
	err := b.writeStateLocked(paused)
	var failure *localstate.WriteError
	// Parent sync follows a successful replacement. Apply the visible state
	// in that case while returning the durability failure to the caller.
	published := err == nil || errors.As(err, &failure) && failure.Stage == "parent_sync"
	if published {
		b.state.Enabled = false
	} else {
		b.issue = previousIssue
	}
	b.mu.Unlock()
	if published {
		b.stopLocked()
	}
	status := b.Status()
	if err == nil {
		return status, nil
	}
	if status.Paired && status.Enabled && pauseWriteRejected(failure) {
		return status, &api.ActionRejectedError{Code: "weixin_pause_not_applied"}
	}
	return status, errors.New("storage")
}

func pauseWriteRejected(failure *localstate.WriteError) bool {
	if failure == nil || failure.MayHavePublished || failure.Completion != nil {
		return false
	}
	switch failure.Stage {
	case "delivery_payload", "encode", "directory", "create", "protect", "write", "sync", "close":
		return true
	case "rename":
		// Permission and destination conflicts prove the replacement did not run.
		// An ambiguous I/O failure at rename cannot certify refusal.
		return errors.Is(failure, os.ErrPermission) || errors.Is(failure, os.ErrExist) ||
			errors.Is(failure, syscall.EISDIR) || errors.Is(failure, syscall.ENOTDIR)
	}
	return false
}
func (b *Bridge) Resume() (Status, error) {
	b.configMu.Lock()
	defer b.configMu.Unlock()
	b.stopLocked()
	b.mu.Lock()
	if b.state.BotID == "" {
		b.mu.Unlock()
		return b.Status(), errors.New("unpaired")
	}
	previousEnabled := b.state.Enabled
	b.state.Enabled = true
	err := b.saveLocked()
	if err == nil {
		b.issue = ""
	} else {
		b.state.Enabled = previousEnabled
	}
	b.mu.Unlock()
	if err == nil {
		b.startLocked()
	}
	return b.Status(), err
}

// The target identifies the saved connection, including for legacy state.
func (b *Bridge) removalTargetLocked() string {
	if b.closed || b.updating || b.state.RemovalID != "" || b.state.BotID == "" {
		return ""
	}
	return textDigest(b.account + "\x00" + b.endpointLocked().Binding)
}
func (b *Bridge) Forget(target string) (Status, error) {
	b.configMu.Lock()
	defer b.configMu.Unlock()
	b.mu.Lock()
	if target == "" || target != b.removalTargetLocked() {
		b.mu.Unlock()
		return b.Status(), &api.ActionRejectedError{Code: "channel_removal_changed"}
	}
	pending := emptyDocument()
	pending.RemovalID = rand.Text()
	checkpointErr := b.writeStateLocked(pending)
	if checkpointErr != nil && localstate.DescribeFailure(checkpointErr).Stage != "parent_sync" {
		b.mu.Unlock()
		return b.Status(), &api.ActionRejectedError{Code: "storage"}
	}
	// Publish pending status and fence worker writes. Admitted work still
	// owns the old inbox and delivery state until stopLocked joins it.
	b.state.Enabled = false
	b.state.RemovalID = pending.RemovalID
	b.mu.Unlock()
	b.stopLocked()
	b.mu.Lock()
	b.state = pending
	b.preparedFiles = nil
	b.qrCode = ""
	b.qrImage = ""
	b.phase = ""
	b.issue = ""
	if checkpointErr != nil {
		b.issue = "storage"
	}
	b.mu.Unlock()
	if checkpointErr != nil {
		return b.Status(), api.ErrChannelRemovalUnconfirmed
	}
	err := b.finishForgetLocked()
	return b.Status(), err
}

// FinishRemoval can only continue the cleanup shown on the requesting surface.
func (b *Bridge) FinishRemoval(removalID string) Status {
	b.configMu.Lock()
	defer b.configMu.Unlock()
	b.mu.Lock()
	current := b.state.RemovalID
	b.mu.Unlock()
	if removalID != "" && current == removalID {
		_ = b.finishForgetLocked()
	}
	return b.Status()
}

// The caller owns configMu. A replacement pairing cannot race this account's
// credential deletion. Missing credentials are an already-settled cleanup.
func (b *Bridge) finishForgetLocked() error {
	b.mu.Lock()
	removalID := b.state.RemovalID
	b.mu.Unlock()
	if removalID == "" {
		return nil
	}
	// A restart can see a renamed checkpoint even if its parent was never
	// synced. Confirm it before any credential access, including explicit retry.
	if err := localstate.SyncParent(b.path); err != nil {
		return errors.New("storage")
	}
	if err := b.secrets.Delete(b.account); err != nil {
		return errors.New("credential")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state.RemovalID = ""
	if err := b.writeStateLocked(b.state); err != nil {
		if localstate.DescribeFailure(err).Stage != "parent_sync" {
			b.state.RemovalID = removalID
			return err
		}
		// Deletion already followed a durable checkpoint. The visible clear
		// settles cleanup. A new credential still requires a durable checkpoint.
		b.issue = ""
	}
	return nil
}
func (b *Bridge) Close() {
	b.configMu.Lock()
	defer b.configMu.Unlock()
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.stopLocked()
}

func textOf(msg message) string {
	var parts []string
	for _, item := range msg.Items {
		if item.Type == 1 && item.Text != nil && item.Text.Text != "" {
			parts = append(parts, item.Text.Text)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}
func (b *Bridge) receive(ctx context.Context, p *protocol) {
	backoff := time.Second
	pollTimeout := 40 * time.Second
	for ctx.Err() == nil {
		b.mu.Lock()
		cursor := b.state.Cursor
		pauseUntil := b.state.PauseUntil
		b.mu.Unlock()
		if remaining := time.Until(time.UnixMilli(pauseUntil)); remaining > 0 {
			sleep(ctx, remaining)
			continue
		}
		work, stop := context.WithTimeout(ctx, pollTimeout)
		result, err := p.getUpdates(work, cursor)
		stop()
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, context.DeadlineExceeded) {
			continue
		}
		if err != nil {
			b.setIssue("network")
			sleep(ctx, backoff)
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		if result.Ret != 0 || result.ErrCode != 0 {
			if result.Ret == -14 || result.ErrCode == -14 {
				b.mu.Lock()
				b.state.PauseUntil = time.Now().Add(time.Hour).UnixMilli()
				b.issue = "session_cooldown"
				_ = b.saveLocked()
				b.mu.Unlock()
				continue
			}
			b.setIssue("remote_error")
			sleep(ctx, backoff)
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second
		if result.TimeoutMS > 0 && result.TimeoutMS <= 120000 {
			pollTimeout = time.Duration(result.TimeoutMS)*time.Millisecond + 5*time.Second
		}
		b.mu.Lock()
		oldCursor, oldInbox, oldPause := b.state.Cursor, b.state.Inbox, b.state.PauseUntil
		oldWindow, oldContext := b.state.Window, b.state.ContextToken
		oldPaused, oldStart := b.state.Delivery.PausedWindow, b.state.Delivery.StartAt
		b.state.PauseUntil = 0
		// Leave headroom in the durable document for delivery state. If a batch
		// fills the inbox, persist its prefix and keep the old cursor. The
		// original message IDs deduplicate that prefix on the next poll.
		queued, _ := json.Marshal(b.state.Inbox)
		queuedBytes, backlog := len(queued), false
		for _, msg := range result.Messages {
			if msg.Type != 1 || msg.Group != "" || msg.From != b.state.OwnerID || (msg.To != "" && msg.To != b.state.BotID) || msg.MessageID == "" {
				continue
			}
			legacy := "weixin:" + b.state.BotID + ":" + string(msg.MessageID)
			key := legacy
			if b.state.Binding != "" {
				key = b.inputIDLocked(msg.MessageID)
				if b.host.TextControl != nil {
					origin, seen := b.host.TextControl.OriginOf(legacy)
					if owner, _, _ := strings.Cut(origin.Conversation, "\x00"); seen && origin.Channel == "weixin" && owner == b.state.OwnerID {
						continue
					}
				}
			}
			if _, seen := b.state.Inputs[key]; seen {
				continue
			}
			duplicate := false
			for _, queued := range b.state.Inbox {
				if queued.ID == key {
					duplicate = true
					break
				}
			}
			if duplicate {
				continue
			}
			in := inbound{ID: key, Text: textOf(msg), ContextToken: msg.ContextToken}
			mediaOf(msg, &in)
			if (in.Text == "" || len(in.Text) > 32<<10) && !in.hasMedia() {
				continue
			}
			controlIn := textchannel.Inbound{Channel: "weixin", Conversation: msg.ContextToken, ID: key, Text: in.Text}
			if b.host.TextControl != nil {
				in.PromptID = b.host.TextControl.SecretPrompt(controlIn)
			}
			if in.PromptID != "" {
				if in.hasMedia() {
					// Private answers must be sent as standalone controls. Do not
					// give either the answer or its attachments model authority.
					in.Media, in.MediaIssue = nil, mediaRejected
				} else {
					in.Secret = true
				}
				in.Text = ""
			}
			if len(in.Text) > 32<<10 {
				in.Text, in.Media, in.MediaIssue = "", nil, mediaTooLarge
			}
			encoded, _ := json.Marshal(in)
			queuedBytes += len(encoded) + 1
			if len(b.state.Inbox) >= 100 || queuedBytes > 2<<20 && len(b.state.Inbox) > 0 {
				backlog = true
				break
			}
			if in.Secret {
				b.secretInbox[key] = controlIn.Text
			}
			b.state.Inbox = append(b.state.Inbox, in)
			// Even an input without a usable context fences the prior window.
			// It cannot authorize another send using the previous token.
			if b.remainingLocked(true) == 0 {
				b.state.Delivery.PausedWindow = b.state.Window.InputID
			}
			if b.state.Delivery.StartAt == 0 {
				b.state.Delivery.StartAt = b.state.Window.InputAt
				if b.state.Delivery.StartAt == 0 {
					b.state.Delivery.StartAt = b.now().UnixMilli()
				}
			}
			b.state.ContextToken = msg.ContextToken
			b.state.Window = sendWindow{OwnerID: b.state.OwnerID, InputID: key, ContextToken: msg.ContextToken, InputAt: b.now().UnixMilli()}
		}
		if !backlog && result.Cursor != "" {
			b.state.Cursor = result.Cursor
		}
		if b.state.Cursor != oldCursor || len(b.state.Inbox) != len(oldInbox) || oldPause != 0 {
			if b.saveLocked() != nil {
				for _, pending := range b.state.Inbox[len(oldInbox):] {
					delete(b.secretInbox, pending.ID)
				}
				b.state.Cursor = oldCursor
				b.state.Inbox = oldInbox
				b.state.PauseUntil = oldPause
				b.state.Window, b.state.ContextToken = oldWindow, oldContext
				b.state.Delivery.PausedWindow, b.state.Delivery.StartAt = oldPaused, oldStart
				b.mu.Unlock()
				sleep(ctx, 5*time.Second)
				continue
			}
		}
		if backlog {
			b.issue = "backlog"
		} else if b.issue == "network" || b.issue == "remote_error" || b.issue == "backlog" || b.issue == "session_cooldown" {
			b.issue = ""
		}
		received := append([]inbound(nil), b.state.Inbox[len(oldInbox):]...)
		owner := b.state.OwnerID
		b.mu.Unlock()
		// Publish authenticated ingress before recovery/dispatch can delay it.
		// Request-ID deduplication keeps the later dispatch echo in its place.
		if b.host.RecordInput != nil {
			for _, in := range received {
				b.recordInput(owner, in, "")
			}
		}
		if backlog {
			sleep(ctx, 5*time.Second)
		}
	}
}
func (b *Bridge) process(ctx context.Context, p *protocol) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		b.dispatch(ctx, p)
		if ctx.Err() != nil {
			return
		}
		b.output(ctx, p)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (b *Bridge) dispatch(ctx context.Context, transports ...*protocol) {
	var knownNotices []textchannel.Notice
	if b.host.TextControl != nil {
		knownNotices = b.host.TextControl.Notices()
	}
	b.mu.Lock()
	if b.state.RemovalID != "" || len(b.state.Inbox) == 0 {
		b.mu.Unlock()
		return
	}
	index := 0
	in := b.state.Inbox[index]
	secretText := b.secretInbox[in.ID]
	controlIn := textchannel.Inbound{Channel: "weixin", Conversation: in.ContextToken, ID: in.ID, Text: in.Text}
	control := in.isControl()
	if !control && in.MediaIssue == "" {
		snapshot := b.host.Snapshot()
		recovery := b.host.Recovery()
		if snapshot.Connection != "ready" && snapshot.Connection != "connected" || recovery.Automatic || recovery.InProgress || recovery.Manual {
			// Keep ordinary input in order, but let an explicit control
			// command reach its original pending request during recovery.
			index = -1
			for i := 1; i < len(b.state.Inbox); i++ {
				candidate := b.state.Inbox[i]
				if candidate.isControl() {
					index = i
					break
				}
			}
			if index < 0 {
				b.mu.Unlock()
				return
			}
			in = b.state.Inbox[index]
			secretText = b.secretInbox[in.ID]
			controlIn = textchannel.Inbound{Channel: "weixin", Conversation: in.ContextToken, ID: in.ID, Text: in.Text}
			control = true
		}
	}
	var p *protocol
	if len(transports) > 0 {
		p = transports[0]
	}
	if state := b.state.Inputs[in.ID]; state != "" && state != "queued" {
		if in.hasMedia() && state == "dispatching" {
			b.mu.Unlock()
			b.finishMediaFailure(ctx, p, in, index, "unknown", "input_uncertain")
			return
		}
		if in.Secret && b.host.TextControl != nil {
			registered := b.expectNoticeLocked(controlIn, knownNotices)
			if b.saveLocked() != nil {
				if registered != "" {
					delete(b.state.Outputs, registered)
				}
				b.mu.Unlock()
				return
			}
			b.host.TextControl.RecoverSecretInput(textchannel.Inbound{Channel: "weixin", Conversation: in.ContextToken, ID: in.ID}, in.PromptID)
		}
		delete(b.secretInbox, in.ID)
		b.state.Inbox = append(b.state.Inbox[:index], b.state.Inbox[index+1:]...)
		_ = b.saveLocked()
		b.mu.Unlock()
		if in.Secret && len(transports) > 0 && transports[0] != nil {
			b.mirrorNotices(ctx, transports[0])
		}
		return
	}
	var files []api.InputFile
	var offsets []int
	var recovery api.RecoveryState
	if in.hasMedia() {
		b.mu.Unlock()
		if in.MediaIssue != "" {
			b.finishMediaFailure(ctx, p, in, index, "rejected", in.MediaIssue)
			return
		}
		if p == nil {
			return
		}
		recovery = b.host.Recovery()
		dir, err := os.MkdirTemp(filepath.Dir(b.path), ".weixin-incoming-")
		if err == nil {
			defer os.RemoveAll(dir)
			err = localstate.ProtectDirectory(dir)
		}
		if err == nil {
			files, offsets, err = prepareInboundMedia(ctx, p, in, dir)
		}
		if ctx.Err() != nil {
			return // the original queue entry remains ready for safe download
		}
		if err != nil {
			issue := mediaFailed
			if errors.Is(err, errInboundSize) {
				issue = mediaTooLarge
			}
			b.finishMediaFailure(ctx, p, in, index, "rejected", issue)
			return
		}
		b.mu.Lock()
	}
	registered := ""
	if control && !localCommand(in.Text) && b.host.TextControl != nil {
		registered = b.expectNoticeLocked(controlIn, knownNotices)
	}
	b.state.Inputs[in.ID] = "dispatching"

	if b.saveLocked() != nil {
		b.state.Inputs[in.ID] = "queued"
		if registered != "" {
			delete(b.state.Outputs, registered)
		}
		b.mu.Unlock()
		return
	}
	owner := b.state.OwnerID
	endpoint := b.endpointLocked()
	b.mu.Unlock()
	if b.host.RecordInput != nil {
		b.recordInput(owner, in, "")
	}
	if control {
		if localCommand(in.Text) {
			b.mu.Lock()
			priorInbox := append([]inbound(nil), b.state.Inbox...)
			priorInput := b.state.Inputs[in.ID]
			delete(b.secretInbox, in.ID)
			b.state.Inputs[in.ID] = "handled"
			b.state.Inbox = append(b.state.Inbox[:index], b.state.Inbox[index+1:]...)
			err := b.saveLocked()
			if err != nil {
				b.state.Inbox = priorInbox
				b.state.Inputs[in.ID] = priorInput
			}
			b.mu.Unlock()
			if err == nil && len(transports) > 0 && transports[0] != nil {
				b.handleLocalCommand(ctx, transports[0], in)
			}
			return
		}
		if b.host.TextControl != nil {
			command := in.Text
			if in.Secret {
				command = secretText
			}
			if in.Secret && command == "" {
				b.host.TextControl.RecoverSecretInput(textchannel.Inbound{Channel: "weixin", Conversation: in.ContextToken, ID: in.ID}, in.PromptID)
			} else {
				controlIn.Text = command
				_ = b.host.TextControl.Handle(ctx, controlIn, b.host.Snapshot())
			}
			if len(transports) > 0 && transports[0] != nil {
				b.mirrorNotices(ctx, transports[0])
			}
		}
		b.mu.Lock()
		delete(b.secretInbox, in.ID)
		b.state.Inputs[in.ID] = "handled"
		b.state.Inbox = append(b.state.Inbox[:index], b.state.Inbox[index+1:]...)
		_ = b.saveLocked()
		b.mu.Unlock()
		return
	}
	if !in.hasMedia() {
		recovery = b.host.Recovery()
	}
	if b.host.TextControl != nil {
		b.mu.Lock()
		conversation := b.state.OwnerID + "\x00" + in.ContextToken
		b.mu.Unlock()
		if err := b.host.TextControl.RecordOrigin(in.ID, textchannel.Origin{Channel: "weixin", Conversation: conversation}); err != nil {
			if in.hasMedia() {
				b.finishMediaFailure(ctx, p, in, index, "rejected", mediaRejected)
				return
			}
			b.mu.Lock()
			b.state.Inputs[in.ID] = "rejected"
			b.state.Inbox = append(b.state.Inbox[:index], b.state.Inbox[index+1:]...)
			_ = b.saveLocked()
			b.mu.Unlock()
			if len(transports) > 0 && transports[0] != nil {
				b.sendControl(ctx, transports[0], in, "来源记录不可用，消息未提交。")
			}
			return
		}
	}
	work, stop := context.WithTimeout(ctx, 30*time.Second)
	receipt, err := b.host.Submit(replyroute.WithSource(work, endpoint), api.Submission{ID: in.ID, Text: in.Text, IngressFence: recovery.Fence, AttachmentOffsets: offsets}, files)
	stop()
	b.mu.Lock()
	if errors.Is(err, api.ErrRecoveryPending) {
		b.state.Inputs[in.ID] = "queued"
		_ = b.saveLocked()
		b.mu.Unlock()
		return
	}
	outcome := receipt.Outcome
	if outcome != "accepted" && outcome != "rejected" {
		outcome = "unknown"
	}
	if err != nil && outcome != "rejected" {
		outcome = "unknown"
	}
	if in.hasMedia() && outcome != "accepted" {
		b.mu.Unlock()
		issue := mediaRejected
		if outcome == "unknown" {
			issue = "input_uncertain"
		}
		b.finishMediaFailure(ctx, p, in, index, outcome, issue)
		return
	}
	b.state.Inputs[in.ID] = outcome
	if outcome == "accepted" {
		if in.hasMedia() && b.state.InboundIssue != "input_uncertain" {
			b.state.InboundIssue = ""
		}
		b.state.HasInput = true
		b.state.AcceptedInputID = in.ID
		if b.state.Window.InputID == in.ID {
			b.state.ContextToken = in.ContextToken
		}
	}
	b.state.Inbox = append(b.state.Inbox[:index], b.state.Inbox[index+1:]...)
	if outcome == "unknown" {
		b.issue = "input_uncertain"
	}
	_ = b.saveLocked()
	b.mu.Unlock()
}
func (b *Bridge) sendControl(ctx context.Context, p *protocol, in inbound, body string) {
	if b.host.TextControl != nil {
		b.mu.Lock()
		owner := b.state.OwnerID
		b.mu.Unlock()
		origin := textchannel.Inbound{Channel: "weixin", Conversation: owner + "\x00" + in.ContextToken, ID: in.ID}
		known := b.host.TextControl.Notices()
		b.mu.Lock()
		b.expectNoticeLocked(origin, known)
		err := b.saveLocked()
		b.mu.Unlock()
		if err != nil {
			return
		}
		b.host.TextControl.Publish(origin, body)
		b.mirrorNotices(ctx, p)
		return
	}
	b.localFeedback(ctx, p, in, body)
}
func (b *Bridge) sendTextOnce(ctx context.Context, p *protocol, key, contextToken, body string) {
	b.sendTextOncePolicy(ctx, p, key, contextToken, body, true)
}
func (b *Bridge) sendTextOncePolicy(ctx context.Context, p *protocol, key, contextToken, body string, critical bool) {
	_ = contextToken // the newest confirmed owner ingress owns the send window
	parts := chunks(body)
	if len(parts) == 1 {
		_, _ = b.sendOne(ctx, p, key, parts[0], critical)
		return
	}
	if len(parts) == 0 || len(parts) > windowSendLimit {
		return
	}
	b.mu.Lock()
	remaining := b.remainingLocked(critical)
	for index := range parts {
		if old, ok := b.state.Outputs[fmt.Sprintf("%s:part:%d", key, index)]; ok && old.State == "accepted" {
			remaining++
		}
	}
	b.mu.Unlock()
	if remaining < len(parts) {
		return // never strand a card before its choices and command
	}
	for index, part := range parts {
		_, state := b.sendOne(ctx, p, fmt.Sprintf("%s:part:%d", key, index), part, critical)
		if state != "accepted" {
			break
		}
	}
}
func outputKey(item api.Item) string { return "item:" + item.ID }
func textDigest(s string) string {
	hash := sha256.Sum256([]byte(s))
	return hex.EncodeToString(hash[:])
}
func markdownApprovalCard(card string) string {
	lines := strings.Split(card, "\n")
	if len(lines) > 0 {
		lines[0] = "**" + lines[0] + "**"
	}
	for i, line := range lines {
		if strings.HasPrefix(line, "[Q") && strings.Contains(line, "] ") || strings.HasPrefix(line, "提示：") {
			lines[i] = "**" + line + "**"
		}
	}
	return strings.Join(lines, "\n")
}
func markdownQuestionCard(card string) string {
	lines := strings.Split(card, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "[Q") && strings.Contains(line, "] ") || strings.HasPrefix(line, "提示：") {
			lines[i] = "**" + line + "**"
		}
	}
	return strings.Join(lines, "\n")
}
func (b *Bridge) mirrorNotices(ctx context.Context, p *protocol) {
	b.observeNotices()
	b.output(ctx, p)
}
