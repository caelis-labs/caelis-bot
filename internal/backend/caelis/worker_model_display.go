package caelis

import (
	"context"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func captureWorkerModel(ctx context.Context, c *client, w *worker) {
	ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	selector := w.Binding.Profile.Model
	if w.Task.Execution != nil {
		selector = w.Task.Execution.Model
	} else if selector == "" {
		sid := w.Binding.SessionId
		var config wire.SessionConfiguration
		if err := c.json(ctx, "GET", "/sessions/"+idPath(sid)+"/configuration", nil, &config, "", ""); err == nil && config.SessionId == sid && config.Profile != nil {
			selector = config.Profile.Model
		}
	}
	w.Task.ModelSelector = selector
	if selector == "" {
		return
	}
	catalog, err := rawCatalog(ctx, c, "model")
	if err != nil {
		return
	}
	for _, candidate := range catalog {
		if candidate.Value == selector {
			w.Task.ModelName = workerCatalogModelName(selector, value(candidate.Display))
			return
		}
	}
}

func workerCatalogModelName(selector, label string) string {
	label = strings.TrimSpace(label)
	if isACPSelector(selector) {
		return strings.TrimPrefix(label, "ACP · ")
	}
	// A qualified catalog name can declare the provider's user-facing alias.
	// Keep endpoint-qualified selectors intact so custom routes stay distinct.
	route, model, qualified := strings.Cut(selector, "/")
	_, namedModel, named := strings.Cut(label, "/")
	if qualified && named && !strings.Contains(route, "@") && strings.EqualFold(model, namedModel) {
		return label
	}
	return ""
}
