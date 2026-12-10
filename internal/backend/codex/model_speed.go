package codex

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// model/list can return bundled OpenAI tiers even on a custom gateway or
// when Codex has disabled the corresponding feature. These optional reads
// gate speed only, leaving the model and effort catalog usable on failure.
func (c *Client) filterModelSpeeds(ctx context.Context, models []api.ModelOption, account *AuthStatus) []api.ModelOption {
	if !slices.ContainsFunc(models, func(m api.ModelOption) bool { return len(m.ServiceTiers) > 0 }) {
		return models
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	features, firstParty := c.modelSpeedFeatures(ctx, account)
	for i := range models {
		models[i].ServiceTiers = slices.DeleteFunc(models[i].ServiceTiers, func(tier api.ServiceTier) bool {
			if !firstParty {
				return true
			}
			switch tier.ID {
			case "flex", "default", "standard":
				return false
			case "ultrafast":
				return !features["ultrafast_mode"]
			case "fast", "priority":
				return !features["fast_mode"]
			default:
				return true
			}
		})
		if id := models[i].DefaultServiceTier; id != "" &&
			!slices.ContainsFunc(models[i].ServiceTiers, func(t api.ServiceTier) bool { return t.ID == id }) {
			models[i].DefaultServiceTier = ""
		}
	}
	return models
}

func (c *Client) modelSpeedFeatures(ctx context.Context, account *AuthStatus) (map[string]bool, bool) {
	var response struct {
		Config *struct {
			Provider       string `json:"model_provider"`
			OpenAIBaseURL  string `json:"openai_base_url"`
			ChatGPTBaseURL string `json:"chatgpt_base_url"`
		} `json:"config"`
	}
	if err := callDecode(ctx, c, "config/read", map[string]bool{"includeLayers": false}, &response); err != nil || response.Config == nil {
		return nil, false
	}
	config := response.Config
	if config.Provider != "" && config.Provider != "openai" {
		return nil, false
	}
	if account == nil {
		auth, err := c.ReadAuthStatus(ctx)
		if err != nil {
			return nil, false
		}
		account = &auth
	}
	if !account.AccountPresent || !account.RequiresOpenAIAuth {
		return nil, false
	}
	endpoint := strings.TrimRight(strings.TrimSpace(config.OpenAIBaseURL), "/")
	switch account.AccountType {
	case "apiKey":
		if endpoint != "" && endpoint != "https://api.openai.com/v1" {
			return nil, false
		}
	case "chatgpt":
		chatEndpoint := strings.TrimRight(strings.TrimSpace(config.ChatGPTBaseURL), "/")
		if (endpoint != "" && endpoint != "https://chatgpt.com/backend-api/codex") || (chatEndpoint != "" && chatEndpoint != "https://chatgpt.com/backend-api") {
			return nil, false
		}
	default:
		return nil, false
	}

	var page struct {
		Data []struct {
			Name    string `json:"name"`
			Enabled bool   `json:"enabled"`
		} `json:"data"`
	}
	features := map[string]bool{}
	if err := callDecode(ctx, c, "experimentalFeature/list", map[string]int{"limit": 1000}, &page); err == nil {
		for _, feature := range page.Data {
			features[feature.Name] = feature.Enabled
		}
	}
	return features, true
}
