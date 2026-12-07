//go:build webfixture

package desktop

import (
	"context"
	"errors"
	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"path/filepath"
)

// NewWebFixture reuses real attachment, preference, projection and draft code.
// It exists only in explicitly tagged fixture builds, never the shipped binary.
func NewWebFixture(root string, engine api.Engine) (*backend.Service, *Service, error) {
	core, s, err := NewHeadlessProduct(root, nil)
	if err != nil {
		return nil, nil, err
	}
	core.Close()
	b := backend.NewService(engine, s.resolveDraftFiles, s.consumeDraftFilesChecked, nil, nil)
	b.ConfigureSetup(webFixtureSetup{})
	b.ConfigureChat(filepath.Join(root, "fixture-chat.sqlite"))
	if err = b.ConfigureDraft(filepath.Join(root, "fixture-draft.json")); err != nil {
		return nil, nil, err
	}
	s.resolveArtifact = func(id string) (string, error) { return backend.ResolveRemoteArtifact(b, id) }
	s.resolveArtifactCopy = func(id string) (api.TaskFileCopy, error) { return backend.ResolveRemoteArtifactCopy(b, id) }
	return b, s, nil
}

// The fixture is already connected to its synthetic adapter. Runtime
// configuration calls have no effect on the host or on the fixture.
type webFixtureSetup struct{}

var errWebFixtureSetup = errors.New("runtime setup unavailable in the web fixture")

func (webFixtureSetup) Overview() api.SetupOverview {
	return api.SetupOverview{Active: "fixture", HasRuntimeChoice: true}
}
func (webFixtureSetup) Profile(string) (api.RuntimeSettings, error) {
	return api.RuntimeSettings{}, errWebFixtureSetup
}
func (webFixtureSetup) Inspect(context.Context, api.RuntimeSettings) (api.SetupState, error) {
	return api.SetupState{}, errWebFixtureSetup
}
func (webFixtureSetup) InspectSaved(context.Context, string) (api.SetupState, error) {
	return api.SetupState{}, errWebFixtureSetup
}
func (webFixtureSetup) Catalog(context.Context, api.SetupRequest) ([]api.SetupChoice, error) {
	return nil, errWebFixtureSetup
}
func (webFixtureSetup) Apply(context.Context, api.SetupRequest) (api.SetupState, error) {
	return api.SetupState{}, errWebFixtureSetup
}
func (webFixtureSetup) Activate(context.Context, api.RuntimeSettings) error {
	return errWebFixtureSetup
}
func (webFixtureSetup) Dismiss() error { return nil }
