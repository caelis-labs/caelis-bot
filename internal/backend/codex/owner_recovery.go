package codex

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/lockwait"
)

// RecoverUnavailableOwner is called only through the fenced manual recovery
// action. Ordinary Connect remains read-only with respect to the lost owner.
// The original IDs and receipts are archived before a fresh owner is started.
func (s *Session) RecoverUnavailableOwner(ctx context.Context) (bool, error) {
	ctx, cancel := s.operation(ctx, 30*time.Second)
	defer cancel()
	if err := lockwait.Lock(ctx, &s.op); err != nil {
		return true, err
	}
	defer s.op.Unlock()
	return s.recoverUnavailableOwner(ctx, false)
}

// The caller holds op. Worker-only explicit recovery shares the native archive
// contract with resident recovery; it does not migrate any existing task.
func (s *Session) recoverUnavailableOwner(ctx context.Context, newWork bool) (bool, error) {
	s.mu.Lock()
	if !s.binding.OwnerUnavailable && !s.binding.OwnerClosing {
		s.mu.Unlock()
		return false, nil
	}
	if s.closed || s.closing || s.client != nil || s.retainedOwner != nil || s.loadErr != nil {
		s.mu.Unlock()
		return true, errors.New("原 owner 恢复状态已变化，请重新读取后再操作")
	}
	wasClosing := s.binding.OwnerClosing
	life, err := s.reconcilePrivateOwnerLocked()
	if err != nil {
		s.update()
		s.mu.Unlock()
		return true, err
	}
	if life == ownerAlive {
		s.update()
		s.mu.Unlock()
		return true, s.connect(ctx) // The exact original owner survived.
	}
	if wasClosing {
		s.update()
		s.mu.Unlock()
		return true, errors.New("原 owner 已确认退出；请查看状态并明确选择建立新连接")
	}
	err = s.archiveOwnerLocked("", newWork)
	if err != nil {
		s.mu.Unlock()
		return true, err
	}
	if newWork {
		s.resetProjection()
	}
	s.mu.Unlock()
	return true, s.connect(ctx)
}

// archiveOwnerLocked preserves native identities and receipts before any new
// connection. With a replacement endpoint, subsequent restarts use that same
// endpoint even if the initial handshake is interrupted.
func (s *Session) archiveOwnerLocked(replacement string, newWork bool) error {
	old := s.binding
	record := lostOwnerRecord{
		Endpoint: old.OwnerEndpoint, Process: old.OwnerProcess, Thread: old.ThreadID,
		LastReceipt: old.LastReceipt, Pending: old.Pending,
		StopRequest: old.CapacityStopRequest, StopThread: old.CapacityStopThread,
		StopTurn: old.CapacityStopTurn, StopPhase: old.CapacityStopPhase,
		StopStatus: old.CapacityStopStatus, StopAccepted: old.CapacityStopAccepted,
		StopState: old.StopState, StopRuns: maps.Clone(old.StopRuns),
		CleanupTargets: slices.Clone(old.CleanupTargets), Children: slices.Clone(old.Children),
		PastThreads: slices.Clone(old.PastThreads), ApprovalIDs: slices.Clone(old.PendingApprovalIDs),
		ToolRenewal: old.ToolRenewal,
	}
	staged := old
	staged.LostOwners = append(slices.Clone(old.LostOwners), record)
	staged.LostOwnerTasks = maps.Clone(old.LostOwnerTasks)
	if staged.LostOwnerTasks == nil {
		staged.LostOwnerTasks = map[string]bool{}
	}
	for id := range old.Tasks {
		if old.LostOwnerTasks[id] {
			continue
		}
		staged.LostOwnerTasks[id] = true
		staged.LostOwners[len(staged.LostOwners)-1].TaskIDs = append(staged.LostOwners[len(staged.LostOwners)-1].TaskIDs, id)
	}
	slices.Sort(staged.LostOwners[len(staged.LostOwners)-1].TaskIDs)
	staged.OwnerUnavailable, staged.OwnerClosing, staged.OwnerEndpoint, staged.OwnerProcess = false, false, replacement, nil
	staged.ThreadID, staged.Pending, staged.LastReceipt = "", nil, nil
	staged.CapacityStopRequest, staged.CapacityStopThread, staged.CapacityStopTurn = "", "", ""
	staged.CapacityStopPhase, staged.CapacityStopStatus, staged.CapacityStopAccepted = "", "", false
	staged.StopState, staged.StopRuns, staged.CleanupTargets = "", nil, nil
	staged.Children, staged.PastThreads, staged.PendingApprovalIDs = nil, nil, nil
	staged.ToolRenewal = nil
	staged.Unsubmitted = false
	staged.DelegationText = ""
	s.binding = staged
	if err := s.save(); err != nil {
		s.binding = old
		return err
	}
	if newWork && old.OwnerProcess.valid() && s.opts.Socket == strings.TrimPrefix(old.OwnerEndpoint, "unix://") {
		s.opts.Socket, s.opts.RequiredSocket = "", false
	}
	s.ownerUnavailableVerified = false
	s.state.ConnectionIssue = ""
	s.state.Phase = "idle"
	s.state.Message = "原 owner 的未确认结果已保留；正在建立新连接"
	s.update()
	return nil
}

// ErrLocalWorkerResidentBinding allows the host to open a separate Worker
// binding for fresh local work after proving the resident endpoint unavailable.
var ErrLocalWorkerResidentBinding = errors.New("original Codex resident owner is required")

// RecoverLocalNewWork prepares the standard local execution endpoint when the
// reopened Worker-only Codex binding cannot reach its private endpoint.
// Existing tasks keep their archived ownership even if the process is alive.
func (w *WorkOwner) RecoverLocalNewWork(ctx context.Context, task string) error {
	return w.engine.recoverLocalNewWork(ctx, task, false)
}

// RecoverLocalNewWorkFromInactiveResident checks whether new work can use a
// separate owner after the host fails to connect this retained resident. It
// cannot rebind the resident, resume its conversation, or move existing tasks.
func (s *Session) RecoverLocalNewWorkFromInactiveResident(ctx context.Context, task string) error {
	return s.recoverLocalNewWork(ctx, task, true)
}

func (s *Session) recoverLocalNewWork(ctx context.Context, task string, inactiveResident bool) error {
	ctx, cancel := s.operation(ctx, 15*time.Second)
	defer cancel()
	if err := lockwait.Lock(ctx, &s.op); err != nil {
		return err
	}
	defer s.op.Unlock()
	s.mu.Lock()
	residentBinding := s.binding.ThreadID != "" || s.binding.Pending != nil || len(s.binding.Scheduled) > 0
	eligibleOwner := s.workerOnly && s.localRetained
	if inactiveResident {
		eligibleOwner = !s.workerOnly && residentBinding
	}
	if !eligibleOwner || s.closed || s.closing || s.loadErr != nil || s.binding.Tasks[task] != nil {
		s.mu.Unlock()
		return errors.New("original Worker owner is required")
	}
	if s.state.Connection == "ready" && s.client != nil && s.client.Err() == nil {
		s.mu.Unlock()
		return nil
	}
	// Only a failed original connection can authorize a separate ledger.
	// No direct recovery attempt gets to probe or replace a resident owner.
	if residentBinding && !s.ownerUnavailableVerified && !errors.Is(s.lastConnectCause, os.ErrNotExist) {
		s.mu.Unlock()
		return errors.New("original Codex resident owner availability is not confirmed")
	}
	old := s.binding.OwnerEndpoint
	privatePath, unix := strings.CutPrefix(old, "unix://")
	shared := controlSocket("")
	if !unix || !filepath.IsAbs(privatePath) || shared == "" || sharedHome(privatePath) != "" ||
		s.binding.OwnerClosing || !s.binding.OwnerProcess.valid() {
		s.mu.Unlock()
		return errors.New("original Codex execution endpoint is required")
	}
	process := *s.binding.OwnerProcess
	life := s.probePrivateOwnerLocked()
	_, pathErr := os.Lstat(privatePath)
	missing := errors.Is(s.lastConnectCause, os.ErrNotExist) && errors.Is(pathErr, os.ErrNotExist)
	if life != ownerGone && (life != ownerAlive || !missing) {
		s.mu.Unlock()
		return errors.New("original Codex execution endpoint is still required")
	}
	// A reopened Worker facade can share the saved resident ledger. Keep
	// the resident and its existing Workers on that exact binding.
	if residentBinding {
		s.mu.Unlock()
		return ErrLocalWorkerResidentBinding
	}
	s.mu.Unlock()
	if err := s.prepareDetachLocked(); err != nil {
		return err
	}
	return s.rebindPreparedLocalWorker(ctx, old, process, "unix://"+filepath.ToSlash(shared))
}

// The caller holds op. Close announces its intent under mu before taking op.
func (s *Session) rebindPreparedLocalWorker(ctx context.Context, original string, process ownerProcessIdentity, replacement string) error {
	s.mu.Lock()
	if s.closed || s.closing || s.binding.OwnerClosing {
		s.mu.Unlock()
		return errors.New("original Codex execution owner is closing")
	}
	if s.binding.OwnerEndpoint != original || s.binding.OwnerProcess == nil || *s.binding.OwnerProcess != process {
		s.mu.Unlock()
		return errors.New("original Codex execution endpoint changed")
	}
	if err := s.archiveOwnerLocked(replacement, true); err != nil {
		s.mu.Unlock()
		return err
	}
	previous, retained := s.client, s.retainedOwner
	s.client, s.retainedOwner = nil, nil
	s.epoch++
	s.reconnectSeq++
	if s.reconnectCancel != nil {
		s.reconnectCancel()
	}
	s.reconnectActive, s.reconnectCancel = false, nil
	s.state.Connection = "offline"
	s.resetProjection()
	s.mu.Unlock()
	if previous != nil {
		previous.detachForReconnect()
	}
	if retained != nil && retained != previous {
		retained.detachForReconnect()
	}
	return s.connect(ctx)
}

func (s *Session) recoverNewWork(ctx context.Context) error {
	ctx, cancel := s.operation(ctx, 30*time.Second)
	defer cancel()
	if err := lockwait.Lock(ctx, &s.op); err != nil {
		return err
	}
	defer s.op.Unlock()
	s.mu.Lock()
	if !s.workerOnly || s.closed || s.closing || s.loadErr != nil {
		s.mu.Unlock()
		return errors.New("original Worker recovery state unavailable")
	}
	if !s.binding.OwnerProcess.valid() {
		// No private process proof means ordinary shared-server reconnect only.
		// A failed endpoint or unreadable PID must never authorize replacement.
		privateUnknown := s.binding.OwnerClosing || s.binding.OwnerUnavailable || s.retainedOwner != nil && !s.retainedOwner.UsesSharedServer()
		s.mu.Unlock()
		if privateUnknown {
			return errors.New("original Worker process identity unavailable")
		}
		return s.connect(ctx)
	}
	life, err := s.reconcilePrivateOwnerLocked()
	if err != nil || life != ownerGone {
		s.update()
		s.mu.Unlock()
		if err != nil {
			return err
		}
		return s.connect(ctx) // Exact original private process is still alive.
	}
	s.mu.Unlock()
	// Capture native pending IDs before the old event projection is detached.
	if err := s.prepareDetachLocked(); err != nil {
		return err
	}
	s.mu.Lock()
	old, retained := s.client, s.retainedOwner
	s.client, s.retainedOwner = nil, nil
	s.epoch++ // Old listeners and child reads cannot publish into the new owner.
	s.reconnectSeq++
	if s.reconnectCancel != nil {
		s.reconnectCancel()
	}
	s.reconnectActive, s.reconnectCancel = false, nil
	s.state.Connection = "offline"
	s.update()
	s.mu.Unlock()
	if old != nil {
		old.detachForReconnect()
	}
	if retained != nil && retained != old {
		retained.detachForReconnect()
	}
	_, err = s.recoverUnavailableOwner(ctx, true)
	return err
}

// The caller holds op and has confirmed terminal native work, completed scoped
// cleanup, and closed this App-owned server. This is the intentional Stop path,
// not permission to replace an unavailable owner during an ordinary read.
func (s *Session) recoverStoppedPrivateOwner(ctx context.Context) (bool, error) {
	s.mu.Lock()
	if !s.binding.OwnerProcess.valid() {
		s.mu.Unlock()
		return false, nil
	} // Nonprocess test/legacy clients keep their existing path.
	life, err := s.reconcilePrivateOwnerLocked()
	if err != nil || life != ownerGone {
		s.mu.Unlock()
		if err == nil {
			err = errors.New("stopped native owner exit is not confirmed; original receipts retained")
		}
		return true, err
	}
	s.retainedOwner = nil // Only the proven exited, intentionally closed process.
	s.mu.Unlock()
	return s.recoverUnavailableOwner(ctx, false)
}
