package backend

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
)

// RuntimeBinding is prepared without changing the resident service. A corrupt
// target draft or configuration cannot displace the current conversation.
type RuntimeBinding struct {
	Engine                                                            api.Engine
	Settings                                                          api.RuntimeSettings
	RuntimeFile, ExecutionFile, WorkFile, DraftFile, PresentationFile string
	Execution                                                         api.ExecutionSettings
	Work                                                              api.WorkExecutionSettings
	Draft                                                             api.Draft
	DraftSend                                                         *draftSend
	Dismissed                                                         string
}

func PrepareRuntimeBinding(root string, settings api.RuntimeSettings, defaults api.ExecutionSettings, engine api.Engine) (RuntimeBinding, error) {
	dir := root
	if settings.Runtime != "codex" {
		dir = filepath.Join(root, "providers", settings.Runtime)
	}
	b := RuntimeBinding{Engine: engine, Settings: settings, RuntimeFile: filepath.Join(root, "runtime.json"), ExecutionFile: filepath.Join(dir, "execution.json"), WorkFile: filepath.Join(dir, "work-execution.json"), DraftFile: filepath.Join(dir, "draft.json"), PresentationFile: filepath.Join(dir, "preview.json"), Draft: api.Draft{ReferenceIDs: []string{}}}
	var err error
	if b.Execution, err = LoadExecutionSettings(b.ExecutionFile, defaults); err != nil {
		return b, err
	}
	if b.Work, err = LoadWorkExecutionSettings(b.WorkFile); err != nil {
		return b, err
	}
	if b.Draft, b.DraftSend, err = readBindingDraft(b.DraftFile); err != nil {
		return b, err
	}
	if data, e := os.ReadFile(b.PresentationFile); e == nil {
		if json.Unmarshal(data, &b.Dismissed) != nil {
			return b, errors.New("目标连接的预览状态无法读取，原文件已保留")
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return b, e
	}
	return b, nil
}

func readBindingDraft(path string) (api.Draft, *draftSend, error) {
	empty := api.Draft{ReferenceIDs: []string{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil, nil
	}
	if err != nil {
		return empty, nil, err
	}
	var stored draftDocument
	if len(data) > 1024*1024 || json.Unmarshal(data, &stored) != nil || (stored.Version != 1 && stored.Version != 2) || len(stored.Draft.Text) > 256*1024 || len(stored.Draft.ReferenceIDs) > 64 || (stored.Send != nil && (stored.Send.ID == "" || len(stored.Send.FileIDs) > 8 || !slices.Contains([]string{"", "accepted", "rejected"}, stored.Send.Outcome))) {
		return empty, nil, errors.New("目标连接的草稿无法读取，原文件已保留")
	}
	stored.Draft.Notice, stored.Draft.AfterSubmissionID = "", ""
	if send, draft := stored.Send, stored.Draft; send != nil && send.Outcome == "accepted" && send.matches(draft) {
		stored.Draft = api.Draft{Revision: draft.Revision + 1, ReferenceIDs: []string{}}
	}
	return stored.Draft, stored.Send, nil
}

func (s *Service) CurrentRuntimeBinding() RuntimeBinding {
	s.configurationMu.Lock()
	s.mu.Lock()
	b := RuntimeBinding{Engine: s.currentEngine(), Settings: s.runtimeSettings, RuntimeFile: s.runtimeFile, ExecutionFile: s.executionFile, WorkFile: s.workExecutionFile, DraftFile: s.draftFile, PresentationFile: s.presentationFile, Execution: s.executionSettings, Work: s.workExecutionSettings, Draft: s.draft, DraftSend: s.draftSend, Dismissed: s.dismissed}
	s.mu.Unlock()
	s.configurationMu.Unlock()
	return b
}

// CommitRuntime fences dispatch only for the local write and route change.
// The outgoing Engine and its independent observation stay alive.
func (s *Service) CommitRuntime(ctx context.Context, b RuntimeBinding, first bool, commit func() error,
	status func() string, submit func(context.Context, api.Submission, []api.InputFile) (api.Receipt, error)) error {
	if err := lockwait.WriteLock(ctx, &s.admission); err != nil {
		return err
	}
	defer s.admission.Unlock()
	if s.restarting {
		return errors.New("runtime operation in progress")
	}
	if err := lockwait.Lock(ctx, &s.runtimeWriteMu); err != nil {
		return err
	}
	defer s.runtimeWriteMu.Unlock()
	s.mu.Lock()
	if first && b.DraftFile != s.draftFile && b.Draft.Text == "" && b.Draft.Quoted == nil &&
		len(b.Draft.ReferenceIDs) == 0 && b.DraftSend == nil && s.draftSend == nil {
		b.Draft = s.draft
		if err := localstate.Write(b.DraftFile, draftDocument{Version: 2, Draft: b.Draft}); err != nil {
			s.mu.Unlock()
			return err
		}
	}
	s.mu.Unlock()
	if err := commit(); err != nil {
		return err
	}
	s.configurationMu.Lock()
	s.mu.Lock()
	if b.DraftFile == s.draftFile {
		b.Draft, b.DraftSend = s.draft, s.draftSend
	}
	s.bindRuntimeLocked(b)
	s.botStatus, s.submitUser = status, submit
	s.setupRequired = false
	s.mu.Unlock()
	s.configurationMu.Unlock()
	s.finishRuntimeBinding()
	return nil
}

// BindRuntime changes only this Bot client's adapter and provider-scoped
// presentation. It never starts, stops, or reconfigures the shared Host.
func (s *Service) BindRuntime(b RuntimeBinding) {
	s.configurationMu.Lock()
	s.mu.Lock()
	s.bindRuntimeLocked(b)
	s.mu.Unlock()
	s.configurationMu.Unlock()
	s.finishRuntimeBinding()
}

func (s *Service) bindRuntimeLocked(b RuntimeBinding) {
	s.runtimeFile, s.runtimeSettings = b.RuntimeFile, b.Settings
	s.runtimeLoadError = nil
	s.executionFile, s.executionSettings = b.ExecutionFile, b.Execution
	s.workExecutionFile, s.workExecutionSettings = b.WorkFile, b.Work
	s.draftFile, s.draft, s.draftSend = b.DraftFile, b.Draft, b.DraftSend
	s.draftClear = draftClear{}
	s.draftLoadError, s.draftNotice, s.pendingDraft = nil, "", nil
	s.quotedDraftReceipt = api.Receipt{}
	s.presentationFile, s.dismissed = b.PresentationFile, b.Dismissed
	s.outbox = nil
	s.botStatus, s.submitUser = nil, nil
	s.presentationRevision++
	s.setEngine(b.Engine)
}
func (s *Service) finishRuntimeBinding() {
	s.recoveryMu.Lock()
	s.recoveryGeneration++
	s.recoveryFlight = nil
	s.recoveryMu.Unlock()
}
