package caelis

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
)

func (s *Session) ExecutionOptions() api.ExecutionOptions {
	return api.ExecutionOptions{DefaultApprovalMode: s.executionMode, ApprovalModes: []api.ApprovalMode{{ID: s.executionMode, Name: "自动审查", Description: "新对话由 Guardian 自动审查额外访问；保留沙箱，现有对话使用创建时的审查配置。"}}}
}
func (s *Session) Models(ctx context.Context) ([]api.ModelOption, error) {
	c, e := setupClient(ctx, s.settings)
	if e != nil {
		return nil, e
	}
	defer c.http.CloseIdleConnections()
	var candidates []wire.SlashArgCandidate
	e = c.json(ctx, "POST", "/completion/slash-arguments", wire.CompletionRequest{Command: pointer("model"), Limit: pointer(1000)}, &candidates, "", "")
	if e != nil {
		return nil, e
	}
	models := modelOptions(candidates)
	if len(candidates) > 0 && len(models) == 0 {
		return nil, &api.SetupBlockedError{Code: "worker_model_authorization_required", Message: "模型服务尚未授权，请在连接与模型中补全授权"}
	}
	return models, nil
}
func (s *Session) ChangeExecution(ctx context.Context, v api.ExecutionSettings, persist func() error) error {
	if e := api.ValidateExecutionSettings(v); e != nil {
		return e
	}
	if v.ApprovalMode != "workspace-write" {
		return errors.New("当前会话的审批策略在创建时固定；模型和推理设置可实时更改")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		if err := lockwait.WriteLock(ctx, &s.step); err != nil {
			return err
		}
		wait, err := s.changeExecutionLocked(ctx, v, persist)
		s.step.Unlock()
		if wait == nil {
			return err
		}
		select {
		case <-wait:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (s *Session) changeExecutionLocked(ctx context.Context, v api.ExecutionSettings, persist func() error) (<-chan struct{}, error) {
	s.mu.Lock()
	host, sid := s.client, s.state.Session.SessionId
	s.mu.Unlock()
	if isACPSelector(v.Model) && (host == nil || !host.residentACP) {
		return nil, errResidentACPUnavailable
	}
	// Reconcile original receipts before another settings mutation. A retry
	// must not turn an unknown write into a new operation with a different ID.
	if err := s.recoverConfigurations(ctx); err != nil {
		return nil, err
	}
	current, err := s.configuration(ctx, sid)
	if err != nil {
		return nil, err
	}
	model := api.WorkModel(v)
	if configuredResidentModel(current, model) {
		if err := persist(); err != nil {
			return nil, err
		}
		s.execution = v
		return nil, nil
	}
	if isACPSelector(v.Model) && current.Profile.ExecutionConfig != nil {
		if !hasDefaultResidentExecution(current.Profile.ExecutionConfig) {
			return nil, errResidentExecutionIncompatible
		}
		s.mu.Lock()
		head := s.conversationLocked()
		if !head.Observed && s.connected && !s.closed {
			// The observation loop needs step to bootstrap the stream. Wait for
			// its notification without holding step, then re-read configuration.
			wait := s.changed
			s.requestRefreshLocked("main")
			s.mu.Unlock()
			return wait, nil
		}
		s.mu.Unlock()
		err = s.switchLegacyResidentToACP(ctx, head, current, v)
	} else {
		err = s.updateResidentModel(ctx, current, model)
	}
	if err != nil {
		return nil, err
	}
	if err := persist(); err != nil {
		return nil, errors.New("运行时已保存设置，本地偏好写入失败；请重新读取设置")
	}
	s.execution = v
	return nil, nil
}

func configuredResidentModel(config wire.SessionConfiguration, model api.WorkExecutionSettings) bool {
	p := config.Profile
	return p.Model == model.Model && value(p.ReasoningEffort) == model.Effort && value(p.ServiceTier) == model.ServiceTier
}

func (s *Session) updateResidentModel(ctx context.Context, current wire.SessionConfiguration, model api.WorkExecutionSettings) error {
	patch := map[string]any{"model": model.Model, "reasoning_effort": model.Effort, "service_tier": model.ServiceTier}
	// ACP profiles reject native source consent. Clear only Bot's own rules
	// in the same revision-fenced model switch.
	if isACPSelector(model.Model) && !isACPSelector(current.Profile.Model) && len(current.Profile.McpServers) != 0 &&
		slices.Contains(s.info.Capabilities, mcpConsentCapability) {
		cfg, servers, err := consentConfiguration(ctx, s.client, current.SessionId)
		if err != nil {
			return err
		}
		if cfg.Revision != current.Revision {
			return api.ErrConversationRenewalDeferred
		}
		for i := range servers {
			if servers[i].Name == privateBotService && len(servers[i].SourceConsents) > 0 {
				if !slices.ContainsFunc(s.profile.McpServers, func(local wire.SessionMCPServer) bool {
					return sameMCPServer(local, servers[i])
				}) {
					return api.ErrConversationRenewalDeferred
				}
				servers[i].SourceConsents = nil
				patch["mcp_servers"] = servers
			}
		}
	}
	_, err := s.updateConfiguration(ctx, current.SessionId, "settings-"+rand.Text(), string(current.Revision), patch)
	return err
}

// A legacy binding's immutable execution config cannot be patched to ACP.
// Reuse the existing idle handoff only when it encoded the standard defaults.
func (s *Session) switchLegacyResidentToACP(ctx context.Context, head api.ConversationState, current wire.SessionConfiguration, selected api.ExecutionSettings) error {
	intent, err := json.Marshal(struct {
		Session, Turn, Revision string
		Model                   api.ExecutionSettings
	}{head.Session, head.Turn, string(current.Revision), selected})
	if err != nil {
		return err
	}
	change := &residentModelChange{revision: current.Revision, settings: selected}
	return s.renewConversationLocked(ctx, "acp-"+digest(intent), head.Session, "", &head.Turn, change)
}
func (s *Session) CurrentExecutionSettings(ctx context.Context) (api.ExecutionSettings, error) {
	v, e := s.Configuration(ctx)
	if e != nil {
		return api.ExecutionSettings{}, e
	}
	return api.ExecutionSettings{Model: v.Profile.Model, Effort: value(v.Profile.ReasoningEffort), ServiceTier: value(v.Profile.ServiceTier), ApprovalMode: "workspace-write"}, nil
}
func (s *Session) ChangeRuntime(ctx context.Context, v api.RuntimeSettings, persist func() error) (api.RuntimeCheck, error) {
	if err := lockwait.WriteLock(ctx, &s.step); err != nil {
		return api.RuntimeCheck{}, err
	}
	defer s.step.Unlock()
	if v.Runtime != "caelis" {
		return api.RuntimeCheck{}, errors.New("不能跨运行时复用绑定")
	}
	snap := s.Snapshot()
	if snap.CanInterrupt || len(snap.Approvals) > 0 || snap.Phase == "unknown" {
		return api.RuntimeCheck{}, errors.New("请先等待当前工作完成")
	}
	if e := ProbeBinding(ctx, v, filepath.Dir(s.path)); e != nil {
		return api.RuntimeCheck{}, e
	}
	if e := persist(); e != nil {
		return api.RuntimeCheck{}, e
	}
	return api.RuntimeCheck{Saved: true, Message: "已保存，下次启动生效"}, nil
}

// ConversationExecution reads the active conversation, including inherited Host defaults.
func (s *Session) ConversationExecution(ctx context.Context) (api.WorkExecutionSettings, error) {
	v, err := s.CurrentExecutionSettings(ctx)
	work := api.WorkModel(v)
	if err != nil || work.Effort != "" || work.Model == "" {
		return work, err
	}
	models, err := s.Models(ctx)
	if err != nil {
		return work, err
	}
	return inheritedWorkEffort(work, models), nil
}

// A nil native session effort means inherit this same model's native default.
// Freeze that effective value for new local/foreign Workers, without changing
// the conversation, model choice or settings. Explicit effort remains explicit.
func inheritedWorkEffort(work api.WorkExecutionSettings, models []api.ModelOption) api.WorkExecutionSettings {
	if work.Effort == "" {
		for _, model := range models {
			if model.Model == work.Model {
				work.Effort = model.DefaultEffort
				break
			}
		}
	}
	return work
}
