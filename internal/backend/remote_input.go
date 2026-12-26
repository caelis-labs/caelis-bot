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
	} else {
		defer s.beginInteraction()()
	}
	s.admission.RLock()
	defer s.admission.RUnlock()
	r := api.Receipt{ID: in.ID, Outcome: "rejected"}
	if s.restarting || s.setupRequired {
		// A desktop restart can fence admission while a channel is still
		// polling. Keep the original queued input before reserving a turn
		// or staging files. Question answers own a separate receipt.
		if !s.setupRequired && in.ID != "" && in.SystemOwner == "" && in.ModelInputOverride == "" {
			return api.Receipt{}, api.ErrRecoveryPending
		}
		return r, errors.New("runtime setup required")
	}
	submit := s.submit
	target := s.currentEngine()
	if in.SystemOwner != "" {
		var err error
		target, err = s.originalResident(&in)
		if err != nil {
			return api.Receipt{}, err
		}
		submit = func(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
			return s.submitOriginal(ctx, target, in, files)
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
	in.FileIDs, in.ReferenceIDs = nil, nil
	ctx, slot, prior := reserveSteer(ctx, target, in)
	if prior.ID != "" {
		return prior, nil
	}
	if slot != nil {
		defer slot.Release()
	}
	in, files, inputErr := s.retainWorkerInputs(ctx, in, files)
	if inputErr != nil {
		r.Message = "附件暂不可用，消息未发送；请检查文件后重试。"
		return r, nil
	}
	if err := s.retainMessageMedia(in, files); err != nil {
		r.Message = "图片预览存储暂不可用，消息未发送"
		return r, nil
	}
	staged := slot != nil
	if slot != nil {
		ctx, r = s.waitSteer(ctx, slot, in, files)
		if r.ID != "" {
			return r, nil
		}
	} else {
		staged = s.stageOutgoing(in, files)
	}
	r, err := submit(ctx, in, files)
	if errors.Is(err, api.ErrRecoveryPending) && r.Outcome != "accepted" && r.Outcome != "unknown" {
		if slot != nil {
			slot.DeferRecovery()
		}
		if staged {
			s.discardOutgoing(in.ID)
		}
		return api.Receipt{}, err
	}
	s.settleOutgoing(in, files, r, staged)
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
		var path string
		var err error
		if historical, ok := engine.(api.HistoricalArtifactResolver); ok && s.chat != nil {
			path, err = historical.ArtifactWithHistory(id, s.chat.Find)
		} else {
			path, err = resolver.Artifact(id)
		}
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
