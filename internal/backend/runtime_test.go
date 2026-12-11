package backend

import (
	"context"
	"errors"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type runtimeFake struct {
	snapshotEngine
	change func(context.Context, api.RuntimeSettings, func() error) (api.RuntimeCheck, error)
}

func (e *runtimeFake) ChangeRuntime(ctx context.Context, v api.RuntimeSettings, persist func() error) (api.RuntimeCheck, error) {
	return e.change(ctx, v, persist)
}

func TestRuntimeSettingsPersistOnlyAfterValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime.json")
	engine := &runtimeFake{}
	s := NewService(engine, nil, nil, nil, nil)
	initial := api.RuntimeSettings{Runtime: "codex"}
	valid := false
	s.ConfigureRuntime(path, initial)
	engine.change = func(_ context.Context, _ api.RuntimeSettings, persist func() error) (api.RuntimeCheck, error) {
		if !valid {
			return api.RuntimeCheck{}, errors.New("invalid executable")
		}
		return api.RuntimeCheck{Saved: true}, persist()
	}
	selected := api.RuntimeSettings{Runtime: "codex", CLIPath: "/local/bin/codex"}
	if _, err := s.SaveRuntimeSettings(context.Background(), selected); err == nil {
		t.Fatal("accepted failed validation")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) || s.RuntimeSettings() != initial {
		t.Fatal("failed validation changed configuration")
	}
	valid = true
	if _, err := s.SaveRuntimeSettings(context.Background(), selected); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadRuntimeSettings(path, "codex")
	if err != nil || loaded != selected {
		t.Fatal("next startup lost the validated path", err)
	}
	if info, err := os.Stat(path); err != nil || !localstate.HasPrivateMode(path, info, 0600) {
		t.Fatal("settings permissions")
	}
	if _, err := s.SaveRuntimeSettings(context.Background(), initial); err != nil {
		t.Fatal(err)
	}
	if loaded, err := LoadRuntimeSettings(path, "codex"); err != nil || loaded.CLIPath != "" {
		t.Fatal("could not return to automatic discovery")
	}
}

func TestProviderMismatchNeverReachesActiveAdapter(t *testing.T) {
	called := false
	e := &runtimeFake{change: func(context.Context, api.RuntimeSettings, func() error) (api.RuntimeCheck, error) {
		called = true
		return api.RuntimeCheck{}, nil
	}}
	s := NewService(e, nil, nil, nil, nil)
	s.ConfigureRuntime(filepath.Join(t.TempDir(), "runtime.json"), api.RuntimeSettings{Runtime: "fixture"})
	if _, err := s.SaveRuntimeSettings(context.Background(), api.RuntimeSettings{Runtime: "codex"}); err == nil || called {
		t.Fatal("cross-provider change reached active adapter")
	}
}
func TestRuntimeDocumentsAreVersionedAndProviderNeutral(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime.json")
	for _, doc := range []string{`{"runtime":"fixture","cliPath":""}`, `{"version":1,"runtime":"fixture","cliPath":""}`} {
		if err := os.WriteFile(path, []byte(doc), 0600); err != nil {
			t.Fatal(err)
		}
		v, err := LoadRuntimeSettings(path, "codex")
		if err != nil || v.Runtime != "fixture" {
			t.Fatal("provider-specific loader", err)
		}
	}
	if err := os.WriteFile(path, []byte(`{"version":2,"runtime":"fixture"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRuntimeSettings(path, "codex"); err == nil {
		t.Fatal("unknown document version accepted")
	}
}

type providerRuntimeFake struct{ runtimeFake }

func (*providerRuntimeFake) ProviderInfo() api.ProviderInfo { return api.ProviderInfo{ID: "codex"} }
func TestRuntimeSettingsCannotScheduleProviderChangeOnRestart(t *testing.T) {
	e := &providerRuntimeFake{}
	s := NewService(e, nil, nil, nil, nil)
	root := t.TempDir()
	path := filepath.Join(root, "runtime.json")
	active := api.RuntimeSettings{Runtime: "codex"}
	if err := SaveActiveRuntimeSettings(root, active); err != nil {
		t.Fatal(err)
	}
	s.ConfigureRuntime(path, active)
	if _, err := s.SaveRuntimeSettings(t.Context(), api.RuntimeSettings{Runtime: "caelis"}); err == nil {
		t.Fatal("configuration edit allowed deferred provider switch")
	}
	if saved, err := LoadRuntimeSettings(path, ""); err != nil || saved != active || s.RuntimeSettings() != active {
		t.Fatal("cross-provider edit changed effective settings", saved, err)
	}
}

func TestRuntimeRoutePublicationFencesLateConnectionEdit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	root := t.TempDir()
	path := filepath.Join(root, "runtime.json")
	original := api.RuntimeSettings{Runtime: "codex"}
	next := api.RuntimeSettings{Runtime: "caelis"}
	if err := SaveActiveRuntimeSettings(root, original); err != nil {
		t.Fatal(err)
	}
	nativeValidated := make(chan struct{})
	source := &runtimeFake{
		change: func(_ context.Context, _ api.RuntimeSettings, persist func() error) (api.RuntimeCheck, error) {
			close(nativeValidated)
			return api.RuntimeCheck{}, persist()
		},
	}
	service := NewService(source, nil, nil, nil, nil)
	service.ConfigureRuntime(path, original)
	target := RuntimeBinding{Engine: &snapshotEngine{}, RuntimeFile: path, Settings: next}
	fileWritten, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	switched := make(chan error, 1)
	go func() {
		switched <- service.CommitRuntime(ctx, target, false, func() error {
			if err := SaveActiveRuntimeSettings(root, next); err != nil {
				return err
			}
			close(fileWritten)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}, nil, nil)
	}()
	select {
	case <-fileWritten:
	case <-ctx.Done():
		t.Fatal("route switch did not reach publication")
	}

	edited := make(chan error, 1)
	go func() {
		_, err := service.SaveRuntimeSettings(ctx, api.RuntimeSettings{Runtime: "codex", CLIPath: "/synthetic/codex"})
		edited <- err
	}()
	select {
	case <-nativeValidated:
	case <-ctx.Done():
		t.Fatal("connection edit did not reach its native callback")
	}
	close(release)
	select {
	case err := <-switched:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("route switch did not complete")
	}
	select {
	case err := <-edited:
		if err == nil {
			t.Fatal("late old connection edit was accepted")
		}
	case <-ctx.Done():
		t.Fatal("connection edit did not return")
	}
	stored, err := LoadRuntimeSettings(path, "")
	if err != nil || stored != next || service.RuntimeSettings() != next {
		t.Fatalf("late connection edit replaced the new route: saved %+v, err %v", stored, err)
	}
}
