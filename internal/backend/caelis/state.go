package caelis

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/backend/contextseed"
	"github.com/caelis-labs/caelis-bot/internal/backend/continuity"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

const (
	lastFullProjectionRebuild = 9
	currentProjectionVersion  = 10
)

// Hold newly observed native inputs until the prompt's receipt can identify
// them exactly. The canonical transcript remains intact, including on restart.
type pendingInput struct {
	VisibleIDs []string `json:"visibleIDs"`
}

type journal struct {
	ManualMCP         *manualMCPAction   `json:"manualMCP,omitempty"`
	SystemFingerprint string             `json:"systemFingerprint,omitempty"`
	SystemSource      api.SystemSource   `json:"systemSource,omitempty"`
	StopTarget        *wire.TurnTarget   `json:"stopTarget,omitempty"`
	Work              *workIntent        `json:"work,omitempty"`
	OriginRequests    []string           `json:"originRequests,omitempty"`
	OriginOwner       string             `json:"originOwner,omitempty"`
	ReceiptID         string             `json:"receiptID,omitempty"`
	HostNotice        bool               `json:"hostNotice,omitempty"`
	PendingInput      *pendingInput      `json:"pendingInput,omitempty"`
	TurnID            string             `json:"turnID,omitempty"`
	Scheduled         bool               `json:"scheduled,omitempty"`
	SelectionHash     string             `json:"selectionHash,omitempty"`
	Digest            string             `json:"digest"`
	Path              string             `json:"path"`
	Body              json.RawMessage    `json:"body,omitempty"`
	Outcome           string             `json:"outcome"`
	Resource          string             `json:"resource,omitempty"`
	Source            wire.SessionSource `json:"source"`

	RenewalDeferred bool `json:"renewalDeferred,omitempty"`
}

// Only old journals derive presentation from their original native source.
// New notices use ordinary evidence input and an independent local marker.
func (j journal) hostNotice() bool {
	return j.HostNotice || j.Source.Kind == "application_summary"
}

// A deferred empty-session create has no prompt or effect in the source
// conversation. Keep reconciling its original receipt without freezing chat.
func (j journal) deferredRenewal(id string) bool {
	return j.Path == "/sessions" && strings.HasPrefix(id, "idle-renew-")
}

// Historical Dream and tool-handoff session creations are retired and must not
// freeze idle conversation state or block later idle renewals.
func (j journal) legacyRenewal(id string) bool {
	return j.Path == "/sessions" && (strings.HasPrefix(id, "tool-renew-") || strings.HasPrefix(id, "dream-renew-"))
}

type view struct {
	LastActivityAt int64 `json:"lastActivityAt,omitempty"`
	// Last canonical main target survives idle bootstrap states that omit it.
	// This is observation evidence only, never authority for a new cancellation.
	HeadTarget      wire.TurnTarget                  `json:"headTarget,omitempty"`
	WorkerOutput    *workerTranscript                `json:"workerOutput,omitempty"`
	InputScopes     map[string]inputScope            `json:"inputScopes,omitempty"`
	Usage           api.ContextUsage                 `json:"-"`
	UsageTurn       string                           `json:"-"`
	ModelTurn       string                           `json:"-"`
	UsageEvidence   string                           `json:"-"`
	Reviews         map[string]reviewFact            `json:"reviews,omitempty"`
	LiveReviews     map[string]reviewFact            `json:"-"`
	CommandCaughtUp bool                             `json:"-"`
	CommandResults  map[string]commandResultEvidence `json:"commandResults,omitempty"`
	ApprovalSeenAt  int64                            `json:"approvalSeenAt,omitempty"`
	ApprovalDirty   bool                             `json:"approvalDirty,omitempty"`
	ApprovalVersion uint64                           `json:"-"`
	Turns           map[string]string                `json:"turns,omitempty"`
	ReplyCandidates map[string]string                `json:"replyCandidates,omitempty"`
	RetiredTurns    map[string]bool                  `json:"retiredTurns,omitempty"`
	Observed        uint64                           `json:"-"`
	State           wire.SessionState                `json:"state"`
	Items           []api.Item                       `json:"items"`
	Cursor          string                           `json:"cursor"`
	HistoryBefore   string                           `json:"historyBefore,omitempty"`
	Seen            deliveryIDs                      `json:"seen"`
	Failure         string                           `json:"failure,omitempty"`
}
type typedRecord struct {
	PluginRevision uint64 `json:"pluginRevision,omitempty"`

	ReceiptID string          `json:"receiptID,omitempty"`
	Path      string          `json:"path"`
	Digest    string          `json:"digest,omitempty"`
	Body      json.RawMessage `json:"body"`
	Result    json.RawMessage `json:"result,omitempty"`
	Outcome   string          `json:"outcome"`
}
type callRecord struct {
	Call    wire.SessionToolCall        `json:"call"`
	Phase   string                      `json:"phase"`
	Receipt *wire.SessionToolCallResult `json:"receipt,omitempty"`
}

type binding struct {
	AppliedPluginRevision uint64 `json:"appliedPluginRevision,omitempty"`

	packed          bool             // keep using compressed pages after the first large checkpoint
	Continuity      continuity.State `json:"continuity,omitempty"`
	migrationSource json.RawMessage

	Context            contextseed.State                    `json:"context,omitempty"`
	ContextInputs      map[string]int                       `json:"contextInputs,omitempty"`
	ContextRequests    map[string]string                    `json:"contextRequests,omitempty"`
	AttachmentCaptions map[string]string                    `json:"attachmentCaptions,omitempty"`
	ChatFiles          map[string]string                    `json:"chatFiles,omitempty"`
	PastSessions       []string                             `json:"pastSessions,omitempty"`
	RenewedBy          string                               `json:"renewedBy,omitempty"`
	CommandFollowups   map[string]commandFollowup           `json:"commandFollowups,omitempty"`
	Version            int                                  `json:"version"`
	ProjectionVersion  int                                  `json:"projectionVersion"`
	StoreID            string                               `json:"storeID"`
	StoreDirectory     string                               `json:"storeDirectory,omitempty"`
	Endpoint           string                               `json:"endpoint"`
	InstanceID         string                               `json:"instanceID"`
	PrincipalID        string                               `json:"principalID"`
	Session            wire.SessionBinding                  `json:"session"`
	CreateID           string                               `json:"createID"`
	Operations         map[string]journal                   `json:"operations"`
	Views              map[string]*view                     `json:"views"`
	Calls              map[string]callRecord                `json:"calls"`
	Typed              map[string]typedRecord               `json:"typed"`
	Configurations     map[string]wire.SessionConfiguration `json:"configurations"`
	WorkSourceIdentity string                               `json:"workSourceIdentity,omitempty"`
	Workers            map[string]worker                    `json:"workers"`
	Grants             map[string]grantRecord               `json:"grants"`
	FinishedTurn       string                               `json:"finishedTurn"`
	LastReceipt        api.Receipt                          `json:"lastReceipt"`

	// Only a live reservation can promote an unsent input to a native journal.
	// A channel can re-enter after a proven pre-dispatch recovery refusal.
	UnsentSteers map[string]unsentSteer `json:"unsentSteers,omitempty"`
}

// privateRead refuses redirected/world-readable metadata and bounds allocations.
func privateRead(path string, limit int64) ([]byte, error) {
	before, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !before.Mode().IsRegular() || !privateState(path, before) {
		return nil, errors.New("私有连接文件权限不安全")
	}
	if e := privateDir(filepath.Dir(path)); e != nil {
		return nil, e
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	after, e := f.Stat()
	if e != nil || !os.SameFile(before, after) {
		return nil, errors.New("连接文件已改变")
	}
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(b)) > limit {
		return nil, errors.New("连接文件读取失败")
	}
	return b, nil
}
func loadBinding(path string) (binding, error) {
	b := binding{Version: 2, Operations: map[string]journal{}, Views: map[string]*view{}, Calls: map[string]callRecord{}}
	b.Typed = map[string]typedRecord{}
	b.Configurations = map[string]wire.SessionConfiguration{}
	b.Workers = map[string]worker{}
	b.Grants = map[string]grantRecord{}
	raw, e := localstate.ReadAfterWritesWith(path, func(path string) ([]byte, error) {
		return privateRead(path, bindingFileLimit)
	})
	if errors.Is(e, os.ErrNotExist) {
		b.ProjectionVersion = currentProjectionVersion
		return b, nil
	}
	if e != nil {
		return b, e
	}
	if err := decodeBinding(raw, &b); err != nil {
		// New publishes a disconnected projection even when recovery is
		// blocked. Never project partial receipts or a damaged view.
		return binding{}, err
	}
	for _, v := range b.Views {
		if v == nil {
			return binding{}, errBindingHistory
		}
	}
	if b.Version != 2 || b.Operations == nil || b.Views == nil || b.Calls == nil {
		return binding{}, errors.New("Caelis 连接记录无法识别，请保留文件")
	}
	// Older settled records encoded an absent raw body as JSON null. Preserve
	// their original outcome/digest; null is absence, not an input to reconcile.
	for id, operation := range b.Operations {
		if bytes.Equal(bytes.TrimSpace(operation.Body), []byte("null")) {
			operation.Body = nil
			b.Operations[id] = operation
		}
	}
	if b.ProjectionVersion > currentProjectionVersion || b.ProjectionVersion < 0 {
		return binding{}, errors.New("Caelis 消息投影版本无法识别，请保留文件")
	}
	// Legacy Workers may already retain the native timestamp of a user input.
	// Preserve it even when an older transcript projection is rebuilt.
	for _, worker := range b.Workers {
		if v := b.Views[worker.Binding.SessionId]; v != nil && v.LastActivityAt == 0 {
			for _, item := range v.Items {
				if item.Kind == "user" {
					v.LastActivityAt = max(v.LastActivityAt, item.SeenAt/1000)
				}
			}
		}
	}
	if b.ProjectionVersion < lastFullProjectionRebuild {
		// Rebuild only the derived transcript with the current projection.
		// Native identity, command journals and desktop receipts remain intact.
		for _, v := range b.Views {
			if v == nil {
				continue
			}
			v.Reviews, v.LiveReviews = nil, nil
			v.Items = []api.Item{}
			v.Cursor = ""
			v.HistoryBefore = ""
			v.Seen = deliveryIDs{}
			v.Failure = ""
			v.Turns = nil
			v.CommandResults = nil
		}
		for id, f := range b.CommandFollowups {
			op := "command-result-" + digest([]byte(b.Session.SessionId+"\x00"+id))
			if j, ok := b.Operations[op]; ok && (j.Outcome == "rejected" || j.Outcome == "conflicted") {
				f.Done = false
				f.DeliveryFailure = j.Outcome
				b.CommandFollowups[id] = f
			}
		}
	}
	if b.ProjectionVersion < currentProjectionVersion {
		if resident := b.Views[b.Session.SessionId]; resident != nil && slices.ContainsFunc(resident.Items, func(item api.Item) bool {
			return item.Kind == "user" && item.SeenAt == 0
		}) {
			// Refresh the recent transcript for original user times. Keep the
			// cached items so replacement still knows their original input scopes.
			resident.Cursor = ""
		}
		b.ProjectionVersion = currentProjectionVersion
	}
	return b, nil
}
func (s *Session) saveLocked() error { return s.saveBindingLocked(localstate.Write) }

// A newer successful save has already superseded the late intent. The file
// writer serializes replacements, even after a caller returned early.
func (s *Session) reconcileUnsentLocked(err error) {
	path := s.path
	localstate.ReconcileUnsent(err, &s.mu, func() {
		if !s.closed && s.path == path && s.checkpointPath == "" {
			_ = s.saveLocked()
		}
	})
}

func (s *Session) saveBindingLocked(write func(string, any) error) error {
	// A failed or late replacement needs a fresh checkpoint even if a
	// subsequent Worker read sees the same run.
	s.checkpointPath = ""
	if s.loadErr != nil {
		return s.loadErr
	}
	if len(s.state.migrationSource) > 0 {
		archive := s.path + ".v1-retired.json"
		existing, err := privateRead(archive, 64<<20)
		if errors.Is(err, os.ErrNotExist) {
			err = privateWrite(archive, s.state.migrationSource)
		} else if err == nil {
			var a, b bytes.Buffer
			if json.Compact(&a, existing) != nil || json.Compact(&b, s.state.migrationSource) != nil || !bytes.Equal(a.Bytes(), b.Bytes()) {
				err = errors.New("Caelis 旧连接归档与迁移来源不一致，请保留文件")
			}
		}
		if err != nil {
			return err
		}
	}
	if e := writeBinding(write, s.path, localstate.EncodeDocument(s.encodeBindingLocked)); e != nil {
		s.issue = "Caelis 连接记录暂未保存；原请求已保留，将自动重试"
		return e
	}
	s.state.migrationSource = nil
	s.checkpointPath = s.path
	if s.issue == "Caelis 连接记录暂未保存；原请求已保留，将自动重试" {
		s.issue = ""
	}
	return nil
}
func (s *Session) bumpLocked() {
	s.publishLocked(s.snapshotLocked())
}

func (s *Session) publishLocked(out api.Snapshot) {
	s.revision++
	out.Revision = s.revision
	s.cached.Store(&out)
	s.projectionPending = false
	recovery := s.recoveryLocked()
	s.cachedRecovery.Store(&recovery)
	close(s.changed)
	s.changed = make(chan struct{})
}
func clone[T any](v T) T { b, _ := json.Marshal(v); var out T; _ = json.Unmarshal(b, &out); return out }
func value[T any](p *T) (z T) {
	if p != nil {
		return *p
	}
	return z
}
func pointer[T any](v T) *T { return &v }

func succeeded(v wire.Outcome) bool { return v == wire.OutcomeAccepted || v == wire.OutcomeCommitted }
func productOutcome(v wire.Outcome) string {
	if succeeded(v) {
		return "accepted"
	}
	if v == wire.OutcomeRejected || v == wire.OutcomeConflicted {
		return "rejected"
	}
	return "unknown"
}

func privateDir(path string) error {
	info, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !info.IsDir() || !privateState(path, info) {
		return errors.New("私有连接目录权限不安全")
	}
	return nil
}
func privateWrite(path string, v any) error { return writeBinding(localstate.Write, path, v) }

func writeBinding(write func(string, any) error, path string, v any) error {
	dir := filepath.Dir(path)
	if e := localstate.EnsurePrivateDirectory(dir); e != nil {
		return e
	}
	if e := privateDir(dir); e != nil {
		return e
	}
	return write(path, v)
}
