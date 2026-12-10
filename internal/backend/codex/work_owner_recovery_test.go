//go:build darwin || linux

package codex

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func newRecoverableWorkerFixture(t *testing.T, path string, id ownerProcessIdentity, task bool) (*WorkOwner, SessionOptions) {
	t.Helper()
	root := t.TempDir()
	opts := SessionOptions{Directory: filepath.Join(root, "Worker"), WorkRoot: filepath.Join(root, "Tasks"), StateFile: filepath.Join(root, "binding.json"), Socket: path}
	seed := NewSession(opts)
	seed.binding.OwnerEndpoint, seed.binding.OwnerProcess = "unix://"+path, &id
	if task {
		seed.binding.Tasks = map[string]*taskRecord{
			"task-11111111111111111111111111111111": {Owner: "codex:original-private", Build: "original-build", Thread: "original-worker-thread", Run: "original-worker-turn", Pending: "original-unknown-request", View: api.Task{ID: "task-11111111111111111111111111111111", Status: "unknown", Outcome: "unknown"}, Requests: map[string]taskReceipt{"original-unknown-request": {Kind: "send", IntentFingerprint: "original-digest", Outcome: "unknown", Phase: "dispatching"}}},
		}
	}
	if err := seed.save(); err != nil {
		t.Fatal(err)
	}
	seed.cancelLife()
	w, err := NewWorkOwner(opts)
	if err != nil {
		t.Fatal(err)
	}
	w.engine.reconnectDelay = func(int) time.Duration { return time.Hour }
	t.Cleanup(func() {
		_ = w.DetachForUpdate(testContext(t))
		w.engine.cancelLife()
	})
	return w, opts
}

func TestWorkerExplicitNewWorkRecoveryFromExitedPrivateOwner(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "empty-readiness"
		if existing {
			name = "retained-unknown-work"
		}
		t.Run(name, func(t *testing.T) {
			cmd, path, id := controlledOwnerProcess(t)
			w, opts := newRecoverableWorkerFixture(t, path, id, existing)
			if err := w.Connect(testContext(t)); err != nil {
				t.Fatal("original native readiness", err)
			}
			w.engine.mu.Lock()
			original := w.engine.client
			w.engine.mu.Unlock()
			if original.UsesSharedServer() {
				t.Fatal("private owner became shared")
			}
			if err := cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait()
			if privateOwnerLifecycle(id) != ownerGone {
				t.Fatal("original controlled process did not exit")
			}
			// Process exit does not mean the asynchronous wire reader has consumed
			// EOF. Connect can still observe the existing ready client until then;
			// that is not a replacement owner. Synchronize the fixture's disconnect.
			select {
			case <-original.Done():
			case <-testContext(t).Done():
				t.Fatal("original client did not observe controlled owner exit")
			}
			// Neither a normal reconnect nor a fresh observer of the same source
			// may silently replace the original native execution owner.
			if err := w.Connect(testContext(t)); err == nil {
				t.Fatal("normal Connect replaced exited original owner")
			}
			var starts atomic.Int32
			w.engine.start = func(ctx context.Context, o Options) (*Client, error) {
				starts.Add(1)
				if o.Socket != "" || o.RequiredSocket {
					return nil, errors.New("stale private endpoint still pinned")
				}
				_, freshPath, freshID := controlledOwnerProcess(t)
				o.Socket, o.RequiredSocket = freshPath, true
				c, err := Start(ctx, o)
				if err != nil {
					return nil, err
				}
				if !c.reattachPrivateOwner(nil, "unix://"+freshPath, freshID) {
					c.detachForReconnect()
					return nil, errors.New("new controlled private process unverified")
				}
				return c, nil
			}
			if err := w.RecoverNewWork(testContext(t)); err != nil || starts.Load() != 1 {
				t.Fatal("explicit new-work recovery", starts.Load(), err)
			}
			if got, err := w.NativeEndpoint(); err != nil || got == "unix://"+path {
				t.Fatal("new actual endpoint not available", got, err)
			}
			if existing {
				old := w.engine.binding.Tasks["task-11111111111111111111111111111111"]
				if !w.engine.binding.LostOwnerTasks[old.View.ID] || old.Owner != "codex:original-private" || old.Thread != "original-worker-thread" || old.Pending != "original-unknown-request" {
					t.Fatal("old work migrated or lost original identity", old)
				}
				q := api.WorkOperationQuery{TaskID: old.View.ID, RequestID: old.Pending, Kind: "send", Fingerprint: "original-digest"}
				if op, err := w.ReadWorkOperation(testContext(t), q); err != nil || op.Outcome != "unknown" {
					t.Fatal("old uncertain effect was rewritten", op, err)
				}
				if _, err := w.SendWork(testContext(t), api.TaskMessage{ID: old.View.ID, RequestID: "cannot-migrate-original", Prompt: "Do not run"}); err == nil {
					t.Fatal("old task resumed on new owner")
				}
			}
			const nextID = "task-22222222222222222222222222222222"
			workspace := filepath.Join(opts.WorkRoot, nextID)
			if err := os.MkdirAll(workspace, 0700); err != nil {
				t.Fatal(err)
			}
			work, err := w.StartWork(testContext(t), api.WorkStart{ID: nextID, Workspace: workspace, Instructions: "Synthetic Worker fixture", TaskStart: api.TaskStart{RequestID: "new-owner-original-create", Title: "New work", Prompt: "Synthetic native request only"}, ExecutionOverride: &api.WorkExecutionSettings{Model: "native-default"}})
			if err != nil || work.Outcome != "accepted" || work.Status != "working" {
				t.Fatal("new owner could not create independent work", work, err)
			}
			if err := w.RecoverNewWork(testContext(t)); err != nil || starts.Load() != 1 {
				t.Fatal("repeated action replaced a living new owner", starts.Load(), err)
			}
			if len(w.engine.binding.LostOwners) != 1 {
				t.Fatal("original native archive duplicated")
			}
		})
	}
}

func TestWorkerNewWorkRecoveryRetainsUnknownLifecycleAndSharedPins(t *testing.T) {
	_, path, id := controlledOwnerProcess(t)
	w, _ := newRecoverableWorkerFixture(t, path, id, true)
	var starts atomic.Int32
	w.engine.start = func(context.Context, Options) (*Client, error) {
		starts.Add(1)
		return nil, errors.New("fixture handshake failure")
	}
	w.engine.ownerLifecycleProbe = func(ownerProcessIdentity) ownerLifecycle { return ownerUnknown }
	if err := w.RecoverNewWork(testContext(t)); err == nil || starts.Load() != 0 || len(w.engine.binding.LostOwners) != 0 {
		t.Fatal("unknown lifecycle authorized replacement", starts.Load(), err)
	}
	states := w.WorkStates()
	if len(states) != 1 || states[0].Activity == api.WorkActivityOwnerUnavailable {
		t.Fatal("unknown process released execution capacity", states)
	}
	w.engine.ownerLifecycleProbe = func(ownerProcessIdentity) ownerLifecycle { return ownerAlive }
	if err := w.RecoverNewWork(testContext(t)); err == nil || starts.Load() != 1 || len(w.engine.binding.LostOwners) != 0 || w.engine.opts.Socket != path || !w.engine.opts.RequiredSocket {
		t.Fatal("living owner was archived or its pin cleared", starts.Load(), err)
	}
	// A shared owner has no private PID+birth binding. Its explicit standard
	// endpoint remains the only reconnect target even when unavailable.
	shared, err := NewWorkOwner(SessionOptions{Directory: t.TempDir(), Socket: path})
	if err != nil {
		t.Fatal(err)
	}
	defer shared.engine.cancelLife()
	shared.engine.start = func(_ context.Context, o Options) (*Client, error) {
		if o.Socket != path || !o.RequiredSocket {
			t.Fatal("shared endpoint pin changed")
		}
		return nil, errors.New("shared fixture unavailable")
	}
	if err := shared.RecoverNewWork(testContext(t)); err == nil || len(shared.engine.binding.LostOwners) != 0 {
		t.Fatal("shared owner became private replacement", err)
	}
}

func TestWorkerFailedNewOwnerPreparationKeepsArchivedProofAcrossReopen(t *testing.T) {
	cmd, path, id := controlledOwnerProcess(t)
	w, opts := newRecoverableWorkerFixture(t, path, id, true)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	w.engine.start = func(context.Context, Options) (*Client, error) {
		return nil, errors.New("fixture replacement temporarily unavailable")
	}
	if err := w.RecoverNewWork(testContext(t)); err == nil || len(w.engine.binding.LostOwners) != 1 {
		t.Fatal("new owner failure lost original archive", err)
	}
	reopened, err := NewWorkOwner(opts) // Host cache intentionally still has old Socket.
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.engine.cancelLife()
	if reopened.engine.opts.Socket != "" || reopened.engine.opts.RequiredSocket {
		t.Fatal("archived private socket cache locked future new work")
	}
	if old := reopened.engine.binding.Tasks["task-11111111111111111111111111111111"]; old.Requests["original-unknown-request"].IntentFingerprint != "original-digest" || old.Requests["original-unknown-request"].Outcome != "unknown" {
		t.Fatal("archived unknown identity changed")
	}
	if !strings.HasPrefix(reopened.engine.binding.LostOwners[0].Endpoint, "unix://") {
		t.Fatal("lost original endpoint proof")
	}
}

func TestLocalWorkerRecoversMissingPrivateEndpointWhileOwnerLives(t *testing.T) {
	_, path, oldIdentity := controlledOwnerProcess(t)
	_, targetPath, _ := controlledOwnerProcess(t)
	_, opts := newRecoverableWorkerFixture(t, path, oldIdentity, true)
	w, err := NewRetainedWorkOwner(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer w.engine.cancelLife()
	defer w.DetachForUpdate(testContext(t))
	home, err := os.MkdirTemp("", "cb-codex-shared-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("CODEX_HOME", home)
	shared := controlSocket(home)
	// This fixture substitutes a native WebSocket App Server at the exact
	// requested shared endpoint, without contacting the user's daemon.
	var starts atomic.Int32
	w.engine.start = func(ctx context.Context, o Options) (*Client, error) {
		if o.Socket == path && o.RequiredSocket && !o.RecoverShared {
			return Start(ctx, o)
		}
		if o.Socket != shared || !o.RequiredSocket || !o.RecoverShared {
			t.Errorf("recovery did not select the standard endpoint: %+v", o)
			return nil, errors.New("wrong endpoint")
		}
		starts.Add(1)
		o.Socket = targetPath
		c, err := Start(ctx, o)
		if err == nil {
			c.rpc.conn.(*socketConnection).endpoint = "unix://" + shared
		}
		return c, err
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := w.Connect(testContext(t)); err == nil || len(w.engine.binding.LostOwners) != 0 {
		t.Fatal("ordinary reconnect replaced original owner", err)
	}
	const old = "task-11111111111111111111111111111111"
	const next = "task-22222222222222222222222222222222"
	if err := w.RecoverLocalNewWork(testContext(t), old); err == nil || starts.Load() != 0 {
		t.Fatal("existing task authorized endpoint replacement", err)
	}
	if err := w.RecoverLocalNewWork(testContext(t), next); err != nil || starts.Load() != 1 {
		t.Fatal("fresh local task failed to recover standard endpoint", starts.Load(), err)
	}
	if privateOwnerLifecycle(oldIdentity) != ownerAlive {
		t.Fatal("recovery stopped the original owner")
	}
	workspace := filepath.Join(opts.WorkRoot, next)
	if err := os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	work, err := w.StartWork(testContext(t), api.WorkStart{ID: next, Workspace: workspace, Instructions: "synthetic",
		TaskStart:         api.TaskStart{RequestID: "new-shared-start", Title: "New work", Prompt: "Synthetic request"},
		ExecutionOverride: &api.WorkExecutionSettings{Model: "native-default"}})
	if err != nil || work.Outcome != "accepted" {
		t.Fatal("fresh work was not accepted by replacement endpoint", work, err)
	}
	original := api.WorkOperationQuery{TaskID: old, RequestID: "original-unknown-request", Kind: "send", Fingerprint: "original-digest"}
	prior, err := w.ReadWorkOperation(testContext(t), original)
	if err != nil || prior.Outcome != "unknown" {
		t.Fatal("original receipt changed", prior, err)
	}
	if _, err := w.SendWork(testContext(t), api.TaskMessage{ID: old, RequestID: "new-followup-to-old", Prompt: "must not run"}); err == nil {
		t.Fatal("old task continued on new owner")
	}
	reopened, err := NewRetainedWorkOwner(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.engine.cancelLife()
	binding := reopened.engine.binding
	if !binding.LostOwnerTasks[old] || binding.Tasks[old].Owner != "codex:original-private" ||
		binding.Tasks[old].Pending != original.RequestID || binding.Tasks[next].Owner == "codex:original-private" ||
		binding.OwnerEndpoint != "unix://"+shared || len(binding.LostOwners) != 1 ||
		binding.LostOwners[0].Endpoint != "unix://"+path || *binding.LostOwners[0].Process != oldIdentity {
		t.Fatal("original and fresh ownership failed to persist")
	}
}

func TestLocalWorkerRecoveryKeepsOriginalBindingWhenCloseWins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.sock")
	process := ownerProcessIdentity{PID: 42, Birth: 123}
	_, opts := newRecoverableWorkerFixture(t, path, process, true)
	w, err := NewRetainedWorkOwner(opts)
	if err != nil {
		t.Fatal(err)
	}
	s := w.engine
	t.Cleanup(s.cancelLife)
	s.start = func(context.Context, Options) (*Client, error) {
		t.Error("recovery tried to start an endpoint after Close")
		return nil, errors.New("unexpected start")
	}
	readBinding := func() []byte {
		t.Helper()
		body, err := os.ReadFile(opts.StateFile)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	before := readBinding()
	closed := make(chan error, 1)
	func() {
		// RecoverLocalNewWork holds op over preparation and endpoint rebinding.
		s.op.Lock()
		defer s.op.Unlock()
		if err := s.prepareDetachLocked(); err != nil {
			t.Fatal(err)
		}
		go func() { closed <- w.Close(testContext(t)) }()
		select {
		case <-s.life.Done():
			// Close marked closing while we still hold op.
		case <-testContext(t).Done():
			t.Fatal("Close did not announce its intent")
		}
		if err := s.rebindPreparedLocalWorker(testContext(t), "unix://"+path, process, "unix:///fixture/replacement.sock"); err == nil {
			t.Fatal("recovery archived the original owner after Close won")
		}
	}()
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	endpoint, archived := s.binding.OwnerEndpoint, len(s.binding.LostOwners)
	s.mu.Unlock()
	if endpoint != "unix://"+path || archived != 0 || string(readBinding()) != string(before) {
		t.Fatal("Close did not leave the original binding and receipts intact")
	}
}

func TestLocalWorkerRecoveryPreservesLiveAndReopenedResidentBinding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.sock")
	_, opts := newRecoverableWorkerFixture(t, path, ownerProcessIdentity{PID: 42, Birth: 123}, true)
	resident := NewSession(opts)
	t.Cleanup(resident.cancelLife)
	resident.binding.ThreadID = "original-resident-thread"
	if err := resident.save(); err != nil {
		t.Fatal(err)
	}
	if !HasResidentBinding(opts.StateFile) {
		t.Fatal("switch-back would not recognize the original resident")
	}
	reopened, err := NewRetainedWorkOwner(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.engine.cancelLife)
	before, err := os.ReadFile(opts.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, owner := range []*WorkOwner{resident.WorkerExecutionOwner().(*WorkOwner), reopened} {
		owner.engine.ownerLifecycleProbe = func(ownerProcessIdentity) ownerLifecycle {
			t.Error("Worker-only recovery evaluated a resident owner for replacement")
			return ownerGone
		}
		owner.engine.start = func(context.Context, Options) (*Client, error) {
			t.Error("recovery attempted a new endpoint for a resident ledger")
			return nil, errors.New("unexpected start")
		}
		if err := owner.RecoverLocalNewWork(testContext(t), "new-worker-task"); err == nil {
			t.Fatal("new Worker could replace the resident owner")
		}
		if owner.engine.binding.ThreadID != "original-resident-thread" || owner.engine.binding.OwnerEndpoint != "unix://"+path ||
			len(owner.engine.binding.LostOwners) != 0 {
			t.Fatal("resident state was replaced")
		}
	}
	after, err := os.ReadFile(opts.StateFile)
	if err != nil || string(after) != string(before) {
		t.Fatal("persisted resident state changed", err)
	}
}

func TestLocalWorkerRecoveryKeepsLiveStaleResidentBinding(t *testing.T) {
	_, path, identity := controlledOwnerProcess(t)
	_, opts := newRecoverableWorkerFixture(t, path, identity, true)
	w, err := NewRetainedWorkOwner(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer w.engine.cancelLife()
	w.engine.binding.ThreadID = "original-resident-thread"
	if err := w.engine.save(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(opts.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := w.Connect(testContext(t)); err == nil {
		t.Fatal("fixture retained an accessible socket")
	}
	const oldTask = "task-11111111111111111111111111111111"
	if err := w.RecoverLocalNewWork(testContext(t), oldTask); err == nil || errors.Is(err, ErrLocalWorkerResidentBinding) {
		t.Fatal("original Worker was offered a new owner", err)
	}
	if err := w.RecoverLocalNewWork(testContext(t), "fresh-local-worker"); !errors.Is(err, ErrLocalWorkerResidentBinding) {
		t.Fatal("fresh Worker could not request independent admission", err)
	}
	after, err := os.ReadFile(opts.StateFile)
	if err != nil || !bytes.Equal(before, after) || privateOwnerLifecycle(identity) != ownerAlive {
		t.Fatal("worker admission changed or stopped the old resident binding", err)
	}
}
