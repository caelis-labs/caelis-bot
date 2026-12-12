package api

import (
	"context"
	"errors"
	"slices"
)

func (v WorkExecutionSettings) Execution() ExecutionSettings {
	return ExecutionSettings{Model: v.Model, Effort: v.Effort, ServiceTier: v.ServiceTier}
}

func WorkModel(v ExecutionSettings) WorkExecutionSettings {
	return WorkExecutionSettings{Model: v.Model, Effort: v.Effort, ServiceTier: v.ServiceTier}
}

// ApplyTaskEffort validates only a creation-time override against the execution
// host. Omission must not make ordinary launches depend on discovery.
func (v *WorkExecutionSettings) ApplyTaskEffort(ctx context.Context, effort string, models func(context.Context) ([]ModelOption, error)) error {
	if effort == "" {
		return nil
	}
	if v.Model == "" {
		return &WorkMessageRejection{Code: "worker_model_unavailable", Cause: errors.New("Choose a model profile to verify effort.")}
	}
	catalog, err := models(ctx)
	if err != nil {
		return &WorkMessageRejection{Code: "worker_catalog_unavailable", Cause: err}
	}
	if err := ValidateWorkExecution(WorkExecutionSettings{Model: v.Model, Effort: effort}, catalog); err != nil {
		code := "worker_effort_unsupported"
		var blocked *SetupBlockedError
		if errors.As(err, &blocked) {
			code = blocked.Code
		}
		return &WorkMessageRejection{Code: code, Cause: err}
	}
	v.Effort = effort
	return nil
}

func ValidateWorkExecution(v WorkExecutionSettings, catalog []ModelOption) error {
	if err := ValidateExecutionSettings(v.Execution()); err != nil {
		return err
	}
	if v.Model == "" {
		return nil
	}
	i := slices.IndexFunc(catalog, func(m ModelOption) bool { return m.Model == v.Model })
	if i < 0 {
		return &SetupBlockedError{Code: "worker_model_unavailable", Message: "该工作模型已不可用，请刷新后重新选择"}
	}
	m := catalog[i]
	if !slices.Contains(m.Efforts, v.Effort) && !(v.Effort == "" && len(m.Efforts) == 0) {
		return &SetupBlockedError{Code: "worker_effort_unsupported", Message: "工作模型不支持所选推理强度"}
	}
	if v.ServiceTier != "" && !slices.ContainsFunc(m.ServiceTiers, func(t ServiceTier) bool { return t.ID == v.ServiceTier }) {
		return &SetupBlockedError{Code: "worker_tier_unsupported", Message: "工作模型不支持所选响应速度"}
	}
	return nil
}
