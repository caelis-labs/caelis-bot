package codex

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type modelEntry struct {
	InputModalities           []string `json:"inputModalities"`
	Model                     string   `json:"model"`
	DisplayName               string   `json:"displayName"`
	Description               string   `json:"description"`
	IsDefault                 bool     `json:"isDefault"`
	DefaultReasoningEffort    string   `json:"defaultReasoningEffort"`
	SupportedReasoningEfforts []struct {
		ReasoningEffort string `json:"reasoningEffort"`
	} `json:"supportedReasoningEfforts"`
	ServiceTiers       []api.ServiceTier `json:"serviceTiers"`
	DefaultServiceTier string            `json:"defaultServiceTier"`
}

func (s *Session) ImageInput(ctx context.Context) (api.ImageInputCapability, error) {
	s.mu.Lock()
	model := s.opts.Execution.Model
	if model == "" {
		model = s.residentExecution.Model
	}
	c, ready := s.client, s.state.Connection == "ready" && !s.closed && !s.closing
	s.mu.Unlock()
	out := api.ImageInputCapability{Model: model, State: "unknown"}
	if !ready || c == nil {
		return out, nil
	}
	catalog, err := c.listModels(ctx)
	if err != nil {
		return out, err
	}
	for _, m := range catalog {
		if m.Model == model || model == "" && m.Default {
			out.Model = m.Model
			if m.ImageInput != nil {
				out.State = "unsupported"
				if *m.ImageInput {
					out.State = "supported"
				}
			}
			return out, nil
		}
	}
	return out, nil
}

func (s *Session) Models(ctx context.Context) ([]api.ModelOption, error) {
	s.mu.Lock()
	c, binary := s.client, s.opts.Binary
	ready := s.state.Connection == "ready" && !s.closed && !s.closing
	s.mu.Unlock()
	if c == nil || !ready {
		return nil, errors.New("连接 Codex 后可加载模型；请在对话窗口检查连接")
	}
	ctx, cancel := s.operation(ctx, 15*time.Second)
	defer cancel()
	// A target-only worker reports capabilities from its own execution host.
	if s.workerOnly {
		return c.models(ctx, nil)
	}
	return sharedModels(ctx, binary, c.home, c, s.start)
}

func (c *Client) models(ctx context.Context, account *AuthStatus) ([]api.ModelOption, error) {
	models, err := c.listModels(ctx)
	if err != nil {
		return nil, err
	}
	models = c.filterModelSpeeds(ctx, models, account)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return models, nil
}

func (c *Client) listModels(ctx context.Context) ([]api.ModelOption, error) {
	result := []api.ModelOption{}
	cursor := ""
	seen := map[string]bool{}
	models := map[string]bool{}
	for range 20 {
		params := map[string]any{"limit": 100, "includeHidden": false}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var page struct {
			Data       []modelEntry `json:"data"`
			NextCursor string       `json:"nextCursor"`
		}
		if err := callDecode(ctx, c, "model/list", params, &page); err != nil {
			return nil, errModelCatalog
		}
		for _, m := range page.Data {
			if m.Model == "" || models[m.Model] {
				continue
			}
			models[m.Model] = true
			efforts := []string{}
			for _, e := range m.SupportedReasoningEfforts {
				if e.ReasoningEffort != "" {
					efforts = append(efforts, e.ReasoningEffort)
				}
			}
			tiers := m.ServiceTiers
			if tiers == nil {
				tiers = []api.ServiceTier{}
			}
			var imageInput *bool
			if m.InputModalities != nil {
				supported := slices.Contains(m.InputModalities, "image")
				imageInput = &supported
			}
			result = append(result, api.ModelOption{Model: m.Model, Name: m.DisplayName, Description: m.Description, Default: m.IsDefault, DefaultEffort: m.DefaultReasoningEffort, Efforts: efforts, ServiceTiers: tiers, DefaultServiceTier: m.DefaultServiceTier, ImageInput: imageInput})
		}
		if page.NextCursor == "" {
			return result, nil
		}
		if seen[page.NextCursor] {
			break
		}
		seen[page.NextCursor] = true
		cursor = page.NextCursor
	}
	return nil, errors.New("模型目录分页异常，请刷新")
}
func (s *Session) ChangeExecution(ctx context.Context, v api.ExecutionSettings, persist func() error) error {
	if err := s.lockUpdateOperation(ctx); err != nil {
		return err
	}
	defer s.op.Unlock()
	s.mu.Lock()
	// Model preferences apply to the next turn; a running turn already owns
	// its execution snapshot. Only a policy change needs the authority fence.
	policyChange := v.ApprovalMode != s.opts.Execution.ApprovalMode
	busy := s.closed || s.closing || policyChange && (s.run != "" || len(s.childRuns) > 0 || s.binding.Pending != nil || len(s.prompts) > 0 || s.state.Phase == "unknown")
	s.mu.Unlock()
	if busy {
		return errors.New("请先结束当前工作并处理待确认事项，再保存模型与权限设置")
	}
	if err := validateExecution(v); err != nil {
		return err
	}
	if v.Model == "" {
		return errors.New("请选择 Codex 目录中的模型")
	}
	catalog, err := s.Models(ctx)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(catalog, func(m api.ModelOption) bool { return m.Model == v.Model })
	if index < 0 {
		return errors.New("该模型已不在 Codex 目录中，请刷新")
	}
	model := catalog[index]
	if !slices.Contains(model.Efforts, v.Effort) && !(v.Effort == "" && len(model.Efforts) == 0) {
		return errors.New("该模型不支持所选推理强度，请重新选择")
	}
	if v.ServiceTier != "" && !slices.ContainsFunc(model.ServiceTiers, func(t api.ServiceTier) bool { return t.ID == v.ServiceTier }) {
		return errors.New("该模型不支持所选速度档位，请重新选择")
	}
	if err = persist(); err != nil {
		return err
	}
	s.mu.Lock()
	if s.opts.Execution.Model != v.Model {
		s.usage, s.usageTurn = api.ContextUsage{}, ""
		s.usageReason = "model_changed"
	}
	s.opts.Execution = v
	s.mu.Unlock()
	return nil
}
func (s *Session) applyExecution(params map[string]any, thread bool) {
	s.applyExecutionSettings(params, thread, s.opts.Execution)
}
func (s *Session) applyExecutionSettings(params map[string]any, thread bool, v api.ExecutionSettings) {
	policy, reviewer, sandbox, kind := "on-request", "auto_review", "workspace-write", "workspaceWrite"
	switch v.ApprovalMode {
	case "ask":
		reviewer = "user"
	case "read-only":
		policy, reviewer, sandbox, kind = "never", "user", "read-only", "readOnly"
	case "full-access":
		policy, reviewer, sandbox, kind = "never", "user", "danger-full-access", "dangerFullAccess"
	}
	if s.opts.RequireApproval {
		policy, reviewer, sandbox, kind = "untrusted", "user", "workspace-write", "workspaceWrite"
	}
	params["approvalPolicy"], params["approvalsReviewer"] = policy, reviewer
	if thread {
		params["sandbox"] = sandbox
	} else {
		p := map[string]any{"type": kind}
		if kind == "workspaceWrite" {
			p["writableRoots"] = []string{s.opts.Directory}
			p["networkAccess"] = false
		}
		params["sandboxPolicy"] = p
	}
	if v.Model == "" {
		return
	} // Preserve native defaults until explicitly configured.
	params["model"] = v.Model
	// Null clears a previous Fast selection; omission would preserve it.
	params["serviceTier"] = nil
	if v.ServiceTier != "" {
		params["serviceTier"] = v.ServiceTier
	}
	if thread {
		config := params["config"].(map[string]any)
		if v.Effort != "" {
			config["model_reasoning_effort"] = v.Effort
		}
	} else {
		params["effort"] = nil
		if v.Effort != "" {
			params["effort"] = v.Effort
		}
	}
}
