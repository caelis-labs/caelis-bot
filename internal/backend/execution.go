package backend

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func LoadExecutionSettings(path string, defaults api.ExecutionSettings) (api.ExecutionSettings, error) {
	v := defaults
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return v, nil
	}
	if err != nil {
		return v, errors.New("无法读取模型设置")
	}
	if json.Unmarshal(b, &v) != nil {
		return v, errors.New("模型设置无法识别，请保留文件并重试")
	}
	if err = api.ValidateExecutionSettings(v); err != nil {
		return v, err
	}
	return v, nil
}
func (s *Service) ConfigureExecution(path string, v api.ExecutionSettings) {
	s.configurationMu.Lock()
	defer s.configurationMu.Unlock()
	s.executionFile = path
	s.executionSettings = v
}
func (s *Service) ExecutionSettings() (api.ExecutionSettings, error) {
	s.configurationMu.Lock()
	engine, saved := s.currentEngine(), s.executionSettings
	s.configurationMu.Unlock()
	if source, ok := engine.(api.ExecutionSettingsSource); ok {
		return source.CurrentExecutionSettings(context.Background())
	}
	return saved, nil
}

// SavedExecutionSettings is the product preference, available even when the
// active Runtime cannot report its effective model.
func (s *Service) SavedExecutionSettings() api.ExecutionSettings {
	s.configurationMu.Lock()
	defer s.configurationMu.Unlock()
	return s.executionSettings
}

func (s *Service) Models(ctx context.Context) ([]api.ModelOption, error) {
	e, ok := s.currentEngine().(api.ExecutionProvider)
	if !ok {
		return nil, errors.New("当前运行时不支持模型设置")
	}
	return e.Models(ctx)
}
func (s *Service) SaveExecutionSettings(ctx context.Context, v api.ExecutionSettings) error {
	if err := api.ValidateExecutionSettings(v); err != nil {
		return err
	}
	engine := s.currentEngine()
	e, ok := engine.(api.ExecutionProvider)
	if !ok {
		return errors.New("当前运行时不支持模型设置")
	}
	return e.ChangeExecution(ctx, v, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		active, err := s.CommitExecutionPreference(engine, v)
		if !active {
			return errors.New("模型设置所属运行时已切换")
		}
		return err
	})
}

// CommitExecutionPreference publishes the preference for the current engine
// after its native adapter has validated the change.
func (s *Service) CommitExecutionPreference(engine api.Engine, v api.ExecutionSettings) (bool, error) {
	s.configurationMu.Lock()
	defer s.configurationMu.Unlock()
	if s.currentEngine() != engine {
		return false, nil
	}
	if err := saveRuntimeSettings(s.executionFile, v); err != nil {
		return true, errors.New("模型设置未能保存，原有设置保持不变")
	}
	s.executionSettings = v
	return true, nil
}

func (s *Service) ExecutionOptions() (api.ExecutionOptions, error) {
	if e, ok := s.currentEngine().(api.ExecutionProvider); ok {
		return e.ExecutionOptions(), nil
	}
	return api.ExecutionOptions{}, errors.New("当前运行时不支持模型设置")
}
