package backend

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

// Presentation state is shared by all renderers. It cannot approve or cancel work.
// Drafts survive surface switches and normal restarts; restoration never sends.
func (s *Service) Draft() api.Draft {
	// A read can reconcile the original native receipt and retry local cleanup.
	// It never dispatches another submission.
	s.mu.Lock()
	var pending draftSend
	if s.draftSend != nil {
		pending = *s.draftSend
	}
	s.mu.Unlock()
	var receipt api.Receipt
	if pending.ID != "" {
		receipt = api.Receipt{ID: pending.ID, Outcome: pending.Outcome}
		if receipt.Outcome == "" {
			engine := s.currentEngine()
			receipt = s.readDraftReceipt(engine, engine.Snapshot(), pending)
			if receipt.Outcome == "" {
				receipt = api.Receipt{ID: pending.ID, Outcome: s.messageMedia.ReceiptStatus(pending.ID)}
			}
		}
		s.observeDraftReceipt(pending, receipt)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.draft
	d.Notice = s.draftNotice
	if s.draftSend != nil {
		if s.draftSend.Outcome == "accepted" {
			d.CleanupPending = true
			d.ConsumedFileIDs = slices.Clone(s.draftSend.FileIDs)
			if d.Notice == "" {
				d.Notice = "消息已发送，但本机草稿或附件清理尚未保存；请重试清理。"
			}
		} else if s.draftSend.Outcome == "rejected" {
			d.RejectedCleanupPending = true
			if d.Notice == "" {
				d.Notice = "发送已拒绝，但本机状态未能保存；请重试读取。"
			}
		} else {
			d.PendingSend = true
			d.ReceiptPending = s.draftSend.dispatching || receipt.ID == s.draftSend.ID && receipt.Pending
		}
	}
	d.ReferenceIDs = slices.Clone(d.ReferenceIDs)
	d.ReferencePositions = slices.Clone(d.ReferencePositions)
	return d
}
func draftReceipt(v api.Snapshot, id string) api.Receipt {
	for _, item := range v.Items {
		if item.Kind == "user" && item.RequestID == id {
			return api.Receipt{ID: id, Outcome: "accepted"}
		}
	}
	if v.LastReceipt.ID == id {
		return v.LastReceipt
	}
	return api.Receipt{}
}

func (s *Service) readDraftReceipt(engine api.Engine, v api.Snapshot, send draftSend) api.Receipt {
	if send.Owner != "" {
		return ReadChatSubmissionReceipt(s, send.Owner, send.ID)
	}
	receipt := draftReceipt(v, send.ID)
	if receipt.Outcome != "" {
		return receipt
	}
	if reader, ok := engine.(api.SubmissionReceiptReader); ok {
		return reader.ReadSubmissionReceipt(send.ID)
	}
	return api.Receipt{}
}

func (s *Service) observeDraftReceipt(send draftSend, receipt api.Receipt) {
	if send.Owner != "" {
		projection := api.Receipt{ID: send.ID, ChatOwner: send.Owner, Outcome: receipt.Outcome, Pending: receipt.Pending}
		if projection.Outcome == "" {
			projection.Outcome, projection.Pending = "unknown", send.dispatching
		}
		s.mu.Lock()
		if current := s.draftSend; current != nil && current.ID == send.ID && current.Owner == send.Owner &&
			current.Outcome == send.Outcome && current.dispatching == send.dispatching && s.quotedDraftReceipt != projection {
			s.quotedDraftReceipt = projection
			s.presentationRevision++
		}
		s.mu.Unlock()
	}
	s.reconcileDraftReceipt(receipt)
}
func (s *Service) SaveDraft(d api.Draft) (api.Draft, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.draftLoadError != nil {
		return s.draft, s.draftLoadError
	}
	// A save already on the wire can cross only the host's own clear for
	// that exact submission. Any intervening user edit advances the revision.
	clear := s.draftClear
	if d.Revision != s.draft.Revision &&
		(clear.submissionID == "" || d.AfterSubmissionID != clear.submissionID ||
			d.Revision != clear.fromRevision || s.draft.Revision != clear.fromRevision+1) {
		return s.draft, errors.New("草稿已在另一处更新，请重新打开输入框")
	}
	if len(d.Text) > 256*1024 || len(d.ReferenceIDs) > 64 || len(d.ReferencePositions) > 64 {
		return s.draft, errors.New("内容过长")
	}
	for _, position := range d.ReferencePositions {
		if position.Offset < 0 || position.Offset > len(d.Text) || !slices.Contains(d.ReferenceIDs, position.ID) {
			return s.draft, errors.New("无效的引用位置")
		}
	}
	d.Quoted = api.BoundQuote(d.Quoted)
	d.Revision = s.draft.Revision + 1
	d.AfterSubmissionID = ""
	// Only the host supplies cleanup and original receipt state.
	d.Notice, d.CleanupPending, d.RejectedCleanupPending, d.PendingSend, d.ReceiptPending, d.ConsumedFileIDs = "", false, false, false, false, nil
	d.ReferenceIDs = slices.Clone(d.ReferenceIDs)
	d.ReferencePositions = slices.Clone(d.ReferencePositions)
	if err := s.persistDraft(d, s.draftSend); err != nil {
		return s.draft, err
	}
	if s.draftSend == nil {
		s.draftNotice = ""
	}
	s.draft, s.draftClear = d, draftClear{}
	return d, nil
}
func (s *Service) clearDraft(input api.Submission) {
	s.mu.Lock()
	revision := s.draft.Revision
	s.mu.Unlock()
	s.clearDraftAtRevision(input, revision)
}
func (s *Service) clearDraftAtRevision(input api.Submission, revision uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.draft.Revision == revision && s.draft.Text == input.Text && slices.Equal(s.draft.ReferenceIDs, input.ReferenceIDs) && sameDraftQuote(s.draft.Quoted, input.Quoted) {
		d := api.Draft{Revision: s.draft.Revision + 1, ReferenceIDs: []string{}}
		if s.draftLoadError != nil || s.persistDraft(d, s.draftSend) != nil {
			s.draftNotice = "消息已发送，但草稿清理未能保存；请勿重复发送。"
			return
		}
		s.draftClear = draftClear{submissionID: input.ID, fromRevision: revision}
		s.draft, s.draftNotice = d, ""
	}
}

func sameDraftQuote(a, b *api.QuotedMessage) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

type draftDocument struct {
	Version int        `json:"version"`
	Draft   api.Draft  `json:"draft"`
	Send    *draftSend `json:"send,omitempty"`
}

// This evidence is local to the live draft binding that performed the clear.
type draftClear struct {
	submissionID string
	fromRevision uint64
}

// Stored before native dispatch. Until the same request's receipt is reconciled,
// the draft and any selected files remain tied to the original submission.
type draftSend struct {
	dispatching  bool
	ID           string             `json:"id"`
	Owner        string             `json:"owner,omitempty"`
	FileIDs      []string           `json:"fileIds"`
	Text         string             `json:"text"`
	ReferenceIDs []string           `json:"referenceIds"`
	Quoted       *api.QuotedMessage `json:"quoted,omitempty"`
	Revision     uint64             `json:"revision"`
	Outcome      string             `json:"outcome,omitempty"`
}

func (s *draftSend) matches(d api.Draft) bool {
	return d.Revision == s.Revision && d.Text == s.Text && slices.Equal(d.ReferenceIDs, s.ReferenceIDs) && sameDraftQuote(d.Quoted, s.Quoted)
}

var errDraftWrite = errors.New("草稿暂未保存，请保留当前内容后重试")

func (s *Service) persistDraft(d api.Draft, send *draftSend) error {
	if err := s.writeDraft(localstate.Write, d, send); err != nil {
		return errDraftWrite
	}
	return nil
}
func (s *Service) writeDraft(write func(string, any) error, d api.Draft, send *draftSend) error {
	d.Notice, d.CleanupPending, d.RejectedCleanupPending, d.PendingSend, d.ReceiptPending, d.ConsumedFileIDs = "", false, false, false, false, nil
	return write(s.draftFile, draftDocument{Version: 2, Draft: d, Send: send})
}

// ReservedDraftFileIDs separates earlier batches from the editable selection.
// Include an unresolved dispatch even after its submitting call has returned.
func ReservedDraftFileIDs(s *Service) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []string
	if send := s.draftSend; send != nil && send.Outcome != "rejected" {
		ids = slices.Clone(send.FileIDs)
	}
	for id := range s.reservedFiles {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

func (s *Service) reserveFiles(ids []string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if s.reservedFiles[id] || s.draftSend != nil && slices.Contains(s.draftSend.FileIDs, id) {
			return false
		}
	}
	if s.reservedFiles == nil {
		s.reservedFiles = map[string]bool{}
	}
	for _, id := range ids {
		s.reservedFiles[id] = true
	}
	return true
}

func (s *Service) releaseFiles(ids []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		delete(s.reservedFiles, id)
	}
}

func (s *Service) reserveDraftSend(ctx context.Context, input api.Submission, revision uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if input.ID == "" {
		return errors.New("附件消息缺少原请求标识，消息未发送")
	}
	if s.draftLoadError != nil {
		return s.draftLoadError
	}
	if s.draftFile == "" {
		return errors.New("本机草稿存储尚未准备好，消息未发送")
	}
	if s.draftSend != nil {
		return errors.New("上一条附件消息仍待核对或清理")
	}
	send := &draftSend{ID: input.ID, Owner: input.SystemOwner, FileIDs: slices.Clone(input.FileIDs), Text: input.Text, ReferenceIDs: slices.Clone(input.ReferenceIDs), Quoted: api.BoundQuote(input.Quoted), Revision: revision, dispatching: true}
	if err := s.writeDraft(localstate.SubmissionWriter(ctx), s.draft, send); err != nil {
		path := s.draftFile
		localstate.ReconcileUnsent(err, &s.mu, func() {
			if s.draftFile == path && s.draftSend == nil && s.draftLoadError == nil {
				if err := s.persistDraft(s.draft, nil); err != nil {
					s.draftNotice = err.Error()
				}
			}
		})
		return errDraftWrite
	}
	s.draftSend = send
	s.quotedDraftReceipt = api.Receipt{}
	return nil
}

func (s *Service) finishDraftDispatch(receipt api.Receipt) {
	s.mu.Lock()
	if s.draftSend != nil && s.draftSend.ID == receipt.ID {
		s.draftSend.dispatching = false
	}
	s.mu.Unlock()
	s.reconcileDraftReceipt(receipt)
}

func (s *Service) reconcileDraftReceipt(receipt api.Receipt) {
	if receipt.ID == "" || receipt.Outcome == "" || receipt.Outcome == "unknown" {
		return
	}
	s.draftReconcileMu.Lock()
	defer s.draftReconcileMu.Unlock()
	s.mu.Lock()
	send := s.draftSend
	if send == nil || send.ID != receipt.ID {
		s.mu.Unlock()
		return
	}
	if receipt.Outcome == "accepted" {
		send.Outcome = "accepted"
		if send.matches(s.draft) {
			s.draftClear = draftClear{submissionID: send.ID, fromRevision: send.Revision}
			s.draft = api.Draft{Revision: s.draft.Revision + 1, ReferenceIDs: []string{}}
		}
		// Keep a durable accepted marker until both stores have been cleaned.
		if err := s.persistDraft(s.draft, send); err != nil {
			s.draftNotice = "消息已发送，但本机清理状态尚未保存；请重试清理。"
		}
	} else if receipt.Outcome != "rejected" {
		s.mu.Unlock()
		return
	} else {
		send.Outcome = "rejected"
	}
	s.mu.Unlock()
	if receipt.Outcome == "accepted" && len(send.FileIDs) > 0 {
		err := errors.New("attachment consumer unavailable")
		if s.consumeFiles != nil {
			err = s.consumeFiles(send.FileIDs)
		}
		if err != nil {
			s.mu.Lock()
			s.draftNotice = "消息已发送，但附件选择清理未能保存；请重试清理。"
			s.mu.Unlock()
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.draftSend != send {
		return
	}
	if err := s.persistDraft(s.draft, nil); err != nil {
		if receipt.Outcome == "accepted" {
			s.draftNotice = "消息已发送，但草稿清理未能保存；请重试清理。"
		} else {
			s.draftNotice = "发送已拒绝，但本机状态未能保存；请重试读取。"
		}
		return
	}
	s.draftSend, s.draftNotice = nil, ""
}
func (s *Service) ConfigureDraft(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.draftFile = path
	s.draftClear = draftClear{}
	draft, send, err := readBindingDraft(path)
	if err != nil {
		s.draftLoadError = errors.New("本机草稿无法读取，原文件已保留；请检查 draft.json 后重新启动")
		s.draftNotice = s.draftLoadError.Error()
		return s.draftLoadError
	}
	s.draft, s.draftSend = draft, send
	return nil
}
func previewKey(v api.Snapshot) string {
	// A preview acknowledges the last visible result. An outgoing user item
	// inserted before an already visible assistant result must not change that
	// result's identity. A newer user item or changed assistant result must.
	var result string
	for _, i := range v.Items {
		if i.Kind == "user" {
			result = "user\x00" + i.ID + "\x00" + i.RequestID + "\x00" + i.Text
		}
		if i.Kind == "assistant" {
			result = "assistant\x00" + i.ID + "\x00" + i.Text
		}
	}
	if result == "" {
		return ""
	}
	h := sha256.Sum256([]byte(result))
	return hex.EncodeToString(h[:])
}
func (s *Service) presentation(v api.Snapshot) api.Snapshot {
	v.PreviewKey = previewKey(v)
	s.mu.Lock()
	v.PreviewDismissed = v.PreviewKey != "" && v.PreviewKey == s.dismissed
	s.mu.Unlock()
	return v
}

// ConfigurePresentation loads only an acknowledgement, never conversation bytes.
func (s *Service) ConfigurePresentation(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.presentationFile = path
	b, e := os.ReadFile(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	return json.Unmarshal(b, &s.dismissed)
}
func (s *Service) DismissPreview(key string) error {
	// Validate the exact product projection supplied to the bubble. Local
	// outbox items and RecentSource are part of that projection, whereas the
	// engine's raw Snapshot is not what the user acknowledged.
	v := s.PetSnapshot()
	if v.CanInterrupt || v.Phase == "unknown" || v.Phase == "sending" {
		return errors.New("当前工作尚未结束")
	}
	for _, a := range v.Approvals {
		if a.Status != "resolved" {
			return errors.New("还有待处理的决定")
		}
	}
	if key == "" || key != previewKey(v) {
		return errors.New("消息已更新，请再试一次")
	}
	if consumer, ok := s.currentEngine().(api.PresentationAcknowledger); ok {
		if e := consumer.AcknowledgePresentation(context.Background(), s.currentEngine().Snapshot()); e != nil {
			return e
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dismissed == key {
		return nil
	}
	if s.presentationFile != "" {
		if err := os.MkdirAll(filepath.Dir(s.presentationFile), 0700); err != nil {
			return err
		}
		b, _ := json.Marshal(key)
		f, e := os.CreateTemp(filepath.Dir(s.presentationFile), ".preview-*")
		if e != nil {
			return e
		}
		defer os.Remove(f.Name())
		if _, e = f.Write(b); e == nil {
			e = f.Sync()
		}
		c := f.Close()
		if e == nil {
			e = c
		}
		if e == nil {
			e = os.Rename(f.Name(), s.presentationFile)
		}
		if e != nil {
			return e
		}
	}
	s.dismissed = key
	s.presentationRevision++
	return nil
}
