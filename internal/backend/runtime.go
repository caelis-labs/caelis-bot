package backend

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"

	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// runtimeDocument accepts the legacy flat document and writes explicit v1.
type runtimeDocument struct {
	Version int `json:"version"`
	api.RuntimeSettings
}

var providerID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

func LoadRuntimeSettings(path, defaultProvider string) (api.RuntimeSettings, error) {
	settings := api.RuntimeSettings{Runtime: defaultProvider}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return settings, errors.New("无法读取连接配置")
	}
	var doc runtimeDocument
	if json.Unmarshal(b, &doc) != nil || (doc.Version != 0 && doc.Version != 1) || !providerID.MatchString(doc.Runtime) {
		return settings, errors.New("连接配置无法识别，请保留文件并重试")
	}
	return doc.RuntimeSettings, nil
}
func (s *Service) ConfigureRuntime(path string, settings api.RuntimeSettings) {
	s.configurationMu.Lock()
	defer s.configurationMu.Unlock()
	s.runtimeFile, s.runtimeSettings = path, settings
}
func (s *Service) ConfigureRuntimeReadError(err error) {
	s.configurationMu.Lock()
	defer s.configurationMu.Unlock()
	s.runtimeLoadError = err
}
func (s *Service) RuntimeSettings() api.RuntimeSettings {
	s.configurationMu.Lock()
	defer s.configurationMu.Unlock()
	return s.runtimeSettings
}
func (s *Service) SaveRuntimeSettings(ctx context.Context, value api.RuntimeSettings) (api.RuntimeCheck, error) {
	s.configurationMu.Lock()
	engine, settings, guard := s.currentEngine(), s.runtimeSettings, s.switchGuard
	s.configurationMu.Unlock()
	// Connection edits are scoped to the selected provider.
	activeProvider := settings.Runtime
	if p, ok := engine.(api.Provider); ok {
		activeProvider = p.ProviderInfo().ID
	}
	if guard != nil {
		if err := guard(); err != nil {
			return api.RuntimeCheck{}, err
		}
	}
	if value.Runtime != activeProvider {
		return api.RuntimeCheck{}, errors.New("select a model to change Runtime")
	}
	e, ok := engine.(api.RuntimeConfigurator)
	if !ok {
		return api.RuntimeCheck{}, errors.New("当前后端不支持修改连接配置")
	}
	return e.ChangeRuntime(ctx, value, func() error {
		if err := lockwait.Lock(ctx, &s.runtimeWriteMu); err != nil {
			return err
		}
		defer s.runtimeWriteMu.Unlock()
		s.configurationMu.Lock()
		defer s.configurationMu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.currentEngine() != engine {
			return errors.New("连接已切换，请重载设置")
		}
		if err := SaveRuntimeProfile(filepath.Dir(s.runtimeFile), value); err != nil {
			return err
		}
		if err := saveRuntimeSettings(s.runtimeFile, runtimeDocument{Version: 1, RuntimeSettings: value}); err != nil {
			return errors.New("检测已通过，但连接配置未能保存")
		}
		s.runtimeSettings = value
		s.runtimeLoadError = nil
		return nil
	})
}
func saveRuntimeSettings(path string, value any) error { return localstate.Write(path, value) }

// SaveActiveRuntimeSettings commits only the successfully connected resident
// selection. Preparing or probing a candidate never changes this file.
func SaveActiveRuntimeSettings(root string, value api.RuntimeSettings) error {
	return saveRuntimeSettings(filepath.Join(root, "runtime.json"), runtimeDocument{Version: 1, RuntimeSettings: value})
}

// Keep per-provider connection identity when the resident selection changes;
// retained Workers must never reconnect through another provider's store.
func SaveRuntimeProfile(root string, value api.RuntimeSettings) error {
	if !providerID.MatchString(value.Runtime) {
		return errors.New("invalid runtime profile")
	}
	return localstate.Write(filepath.Join(root, "runtime-profiles", value.Runtime+".json"), runtimeDocument{Version: 1, RuntimeSettings: value})
}
