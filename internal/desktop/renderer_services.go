//go:build (darwin && cgo) || windows

package desktop

import (
	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Both native hosts must register the same renderer boundary.
func rendererServices(shell *Service, core *backend.Service) []application.Service {
	return []application.Service{application.NewService(&Renderer{shell}), application.NewService(backend.NewRenderer(core))}
}
