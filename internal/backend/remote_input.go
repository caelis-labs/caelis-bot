package backend

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerfiles"
)

// SubmitRemote uses the same resident submission and admission checks as the
// composer. Files are supplied by a native owner, never by a renderer. A second
// client must not consume or clear the desktop's unfinished draft.
func SubmitRemote(ctx context.Context, s *Service, in api.Submission, files []api.InputFile) (api.Receipt, error) {
	if in.SystemOwner == "" {
		defer s.beginUserActivity()()
	}
	s.admission.RLock()
	defer s.admission.RUnlock()
	r := api.Receipt{ID: in.ID, Outcome: "rejected"}
	if s.restarting || s.setupRequired {
		return r, errors.New("runtime setup required")
	}
	submit := s.submit
	if in.SystemOwner != "" {
		// An answer belongs to the original question's Session. The adapter
		// rechecks the owner fence before native dispatch.
		found := false
		owners := []api.Engine{s.currentEngine()}
		if s.residentEngines != nil {
			owners = s.residentEngines()
		}
		for _, engine := range owners {
			snapshot := engine.Snapshot()
			if snapshot.RuntimeOwner != in.SystemOwner {
				continue
			}
			if found || snapshot.Connection != "ready" {
				return api.Receipt{}, api.ErrRecoveryPending
			}
			if source, ok := engine.(api.RecoverySource); ok {
				recovery := source.RecoveryState()
				if recovery.Automatic || recovery.InProgress {
					return api.Receipt{}, api.ErrRecoveryPending
				}
				in.NativeIngressFence = recovery.Fence
			}
			found = true
			submit = engine.Submit
		}
		if !found {
			return api.Receipt{}, api.ErrRecoveryPending
		}
	} else {
		// Read the Control generation and native owner in one recovery
		// observation; native admission rechecks its own fence.
		s.recoveryMu.Lock()
		state, nativeFence := s.recoveryStateWithNativeLocked()
		s.recoveryMu.Unlock()
		if state.Automatic || state.InProgress || in.IngressFence != "" && in.IngressFence != state.Fence {
			return api.Receipt{}, api.ErrRecoveryPending
		}
		in.NativeIngressFence = nativeFence
	}
	s.mu.Lock()
	initializer := s.initializer
	s.mu.Unlock()
	if initializer != nil && initializer.Initialization().Status != "accepted" {
		return r, errors.New("Bot initialization required")
	}
	in.FileIDs, in.ReferenceIDs = nil, nil
	in, files, inputErr := s.retainWorkerInputs(ctx, in, files)
	if inputErr != nil {
		r.Message = "附件暂不可用，消息未发送；请检查文件后重试。"
		return r, nil
	}
	if err := s.retainMessageMedia(in, files); err != nil {
		r.Message = "图片预览存储暂不可用，消息未发送"
		return r, nil
	}
	staged := s.stageOutgoing(in, files)
	r, err := submit(ctx, in, files)
	if errors.Is(err, api.ErrRecoveryPending) {
		if staged {
			s.discardOutgoing(in.ID)
		}
		return api.Receipt{}, err
	}
	s.finishOutgoing(in.ID, r)
	s.recordInput(in, files, r)
	return r, err
}

func ObserveSubmissions(s *Service, observer func(api.Submission, []api.InputFile, api.Receipt)) {
	s.mu.Lock()
	s.submissionObserver = observer
	s.mu.Unlock()
}

// ResolveRemoteArtifact keeps export restricted to artifacts already owned by
// the backend. A Telegram identifier cannot be turned into an arbitrary path.
func ResolveRemoteArtifact(s *Service, id string) (string, error) {
	value, err := ResolveRemoteArtifactCopy(s, id)
	return value.Path, err
}

// ResolveRemoteArtifactCopy keeps the verified native name beside the owned
// local bytes. It is host-only; TaskFileCopy.Path is never serialized to clients.
func ResolveRemoteArtifactCopy(s *Service, id string) (api.TaskFileCopy, error) {
	if workerfiles.IsInputReference(id) {
		return s.uploadArtifactCopy(id)
	}
	if value, ok, err := s.taskArtifactCopy(id); ok {
		return value, err
	}
	s.admission.RLock()
	defer s.admission.RUnlock()
	if s.restarting || s.setupRequired {
		return api.TaskFileCopy{}, errors.New("artifact unavailable")
	}
	active := s.currentEngine()
	owners := []api.Engine{active}
	if s.residentEngines != nil {
		owners = s.residentEngines()
	}
	var result api.TaskFileCopy
	for _, engine := range owners {
		resolver, ok := engine.(api.ArtifactResolver)
		if !ok {
			continue
		}
		path, err := resolver.Artifact(id)
		if err != nil {
			continue
		}
		if result.ID != "" {
			return api.TaskFileCopy{}, errors.New("ambiguous original artifact owner")
		}
		result = api.TaskFileCopy{ID: id, Name: filepath.Base(path), Path: path}
	}
	if result.ID != "" {
		return result, nil
	}
	return api.TaskFileCopy{}, errors.New("artifact unavailable")
}
