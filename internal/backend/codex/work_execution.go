package codex

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func (s *Session) ChangeWorkExecution(ctx context.Context, v api.WorkExecutionSettings, persist func() error) error {
	if err := s.lockUpdateOperation(ctx); err != nil {
		return err
	}
	defer s.op.Unlock()
	var catalog []api.ModelOption
	if v.Model != "" {
		var err error
		catalog, err = s.Models(ctx)
		if err != nil {
			return err
		}
	}
	if err := api.ValidateWorkExecution(v, catalog); err != nil {
		return err
	}
	if err := persist(); err != nil {
		return err
	}
	s.mu.Lock()
	s.opts.WorkExecution = v
	s.mu.Unlock()
	return nil
}

// Read effective Runtime configuration, not model/list's catalog default and
// not the resident Bot thread. Failed reads are not an absent model.
func (s *Session) resolveWorkExecution(ctx context.Context, workspace string, override *api.WorkExecutionSettings) (api.WorkExecutionSettings, error) {
	s.mu.Lock()
	v, fallback, c := s.opts.WorkExecution, api.WorkModel(s.opts.Execution), s.client
	if fallback.Model == "" {
		fallback = s.residentExecution
	}
	s.mu.Unlock()
	if override != nil {
		// An explicit empty override clears the saved Worker preference only.
		v = *override
	}
	if v.Model != "" {
		return v, nil
	}
	native, err := readRuntimeDefault(ctx, c, workspace)
	if err != nil {
		return v, err
	}
	if native.Model == "" {
		return fallback, nil
	}
	return native, nil
}

// RuntimeDefault reads configured model metadata only. A native built-in or an
// unreadable default stays absent; model/list's recommendation is not a default.
func (s *Session) RuntimeDefault(ctx context.Context) (api.WorkExecutionSettings, error) {
	s.mu.Lock()
	c, workspace := s.client, s.opts.Directory
	s.mu.Unlock()
	if c == nil {
		return api.WorkExecutionSettings{}, errors.New("Codex unavailable")
	}
	return readRuntimeDefault(ctx, c, workspace)
}

func readRuntimeDefault(ctx context.Context, c *Client, workspace string) (api.WorkExecutionSettings, error) {
	var response struct {
		Config *struct {
			Model       json.RawMessage `json:"model"`
			Effort      string          `json:"model_reasoning_effort"`
			ServiceTier string          `json:"service_tier"`
		} `json:"config"`
	}
	if err := callDecode(ctx, c, "config/read", map[string]any{"includeLayers": false, "cwd": workspace}, &response); err != nil || response.Config == nil {
		return api.WorkExecutionSettings{}, errors.New("无法读取 Codex 默认模型；请检查连接后重试，或手动指定工作模型")
	}
	var model string
	if json.Unmarshal(response.Config.Model, &model) != nil {
		return api.WorkExecutionSettings{}, errors.New("Codex 默认模型配置不完整，请重试或手动指定工作模型")
	}
	if model == "" {
		return api.WorkExecutionSettings{}, nil
	}
	return api.WorkExecutionSettings{Model: model, Effort: response.Config.Effort, ServiceTier: response.Config.ServiceTier}, nil
}

// The native receipt pins even a built-in default when neither Runtime nor Bot
// explicitly selected a model. Legacy tasks resume without model overrides and
// acquire this receipt before the next turn.
type threadExecutionResponse struct {
	Thread          nativeThread `json:"thread"`
	Model           string       `json:"model"`
	ModelProvider   string       `json:"modelProvider"`
	ReasoningEffort string       `json:"reasoningEffort"`
	ServiceTier     string       `json:"serviceTier"`
}

func (r threadExecutionResponse) execution() *api.WorkExecutionSettings {
	return &api.WorkExecutionSettings{Model: r.Model, Effort: r.ReasoningEffort, ServiceTier: r.ServiceTier}
}

// Record display facts once, alongside the new thread's receipt. The native
// provider ID remains separate, since it is required to restore the thread.
func readWorkModelConnection(ctx context.Context, c *Client, workspace string, receipt threadExecutionResponse) (selector string, endpointOverride bool) {
	if receipt.ModelProvider != "openai" || receipt.Model == "" {
		return "", false
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var response struct {
		Config *struct {
			Provider string `json:"model_provider"`
			BaseURL  string `json:"openai_base_url"`
		} `json:"config"`
	}
	if err := callDecode(ctx, c, "config/read", map[string]any{"includeLayers": false, "cwd": workspace}, &response); err != nil || response.Config == nil {
		return "", false
	}
	if p := response.Config.Provider; p != "" && p != receipt.ModelProvider {
		return "", false
	}
	model := receipt.Model
	if strings.TrimSpace(response.Config.BaseURL) != "" {
		if !strings.Contains(model, "/") {
			model = receipt.ModelProvider + "/" + model
		}
		return model, true
	}
	if strings.Contains(model, "/") {
		return model, false
	}
	auth, err := c.ReadAuthStatus(ctx)
	if err != nil || !auth.AccountPresent || !auth.RequiresOpenAIAuth {
		return "", false
	}
	switch auth.AccountType {
	case "chatgpt":
		return "codex/" + model, false
	case "apiKey":
		return "openai/" + model, false
	default:
		return "", false
	}
}

func (s *Session) applyWorkExecution(params map[string]any, thread bool, t *taskRecord) {
	v := s.opts.Execution
	v.Model, v.Effort, v.ServiceTier = "", "", ""
	if t.Execution != nil {
		v.Model, v.Effort, v.ServiceTier = t.Execution.Model, t.Execution.Effort, t.Execution.ServiceTier
	}
	s.applyExecutionSettings(params, thread, v)
	if thread && t.ModelProvider != "" {
		params["modelProvider"] = t.ModelProvider
	}
}

// ConversationExecution follows the resident thread's confirmed model when the
// user has not saved an explicit override. Catalog defaults are recommendations,
// not evidence of the model already selected by thread/start or thread/resume.
func (s *Session) ConversationExecution(ctx context.Context) (api.WorkExecutionSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Connection != "ready" || s.closed || s.closing {
		return api.WorkExecutionSettings{}, errors.New("Codex conversation unavailable")
	}
	v := api.WorkModel(s.opts.Execution)
	if v.Model == "" {
		v = s.residentExecution
	}
	if v.Model == "" {
		return v, errors.New("Codex conversation model unavailable")
	}
	return v, nil
}
