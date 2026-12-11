package api

import "context"

// Setup is a user-only management surface. It is never exposed to model tools.
// Secrets are write-only arguments and must not enter settings or operation journals.
type SetupRequest struct {
	Parameters *WorkExecutionSettings `json:"parameters,omitempty"`
	LoginID    string                 `json:"loginId,omitempty"` // Product attempt fence, never an OAuth secret.
	Settings   RuntimeSettings        `json:"settings"`
	Action     string                 `json:"action"`
	Provider   string                 `json:"provider"`
	BaseURL    string                 `json:"baseUrl"`
	Model      string                 `json:"model"`
	APIKey     string                 `json:"apiKey"`
}
type SetupChoice struct {
	Parameters *ModelOption `json:"parameters,omitempty"`
	Value      string       `json:"value"`
	Label      string       `json:"label"`
	NoAuth     bool         `json:"noAuth"`
	Current    bool         `json:"current"`
}

// SetupLogin is an ephemeral user-only challenge. Never persist or broadcast it.
// ExpiresAt is Bot's local display/cancellation deadline, not an issuer claim.
type SetupLogin struct {
	ID              string `json:"id"`
	State           string `json:"state"`
	UserCode        string `json:"userCode,omitempty"`
	VerificationURL string `json:"verificationUrl,omitempty"`
	ExpiresAt       string `json:"expiresAt,omitempty"`
}
type SetupState struct {
	CatalogStale      bool        `json:"catalogStale,omitempty"`
	CatalogRefreshing bool        `json:"catalogRefreshing,omitempty"`
	CatalogUpdatedAt  string      `json:"catalogUpdatedAt,omitempty"`
	Login             *SetupLogin `json:"login,omitempty"`

	AgentName              string                 `json:"agentName,omitempty"`
	ResidentACP            bool                   `json:"residentACP,omitempty"`
	ServiceUpdateAvailable bool                   `json:"serviceUpdateAvailable"` // Installed CLI is newer than the running Host.
	ServiceVersion         string                 `json:"serviceVersion"`
	ServiceState           string                 `json:"serviceState"` // running, unknown (Caelis only)
	SelectedExecution      *WorkExecutionSettings `json:"selectedExecution,omitempty"`
	SelectedModel          string                 `json:"selectedModel"`
	Settings               RuntimeSettings        `json:"settings"`
	Installation           RuntimeStatus          `json:"installation"`
	State                  string                 `json:"state"` // missing, service, unavailable, incompatible, login, models, ready
	Message                string                 `json:"message"`
	Models                 []SetupChoice          `json:"models"`
	LoginPending           bool                   `json:"loginPending"`
	AccountType            string                 `json:"accountType"`
}
type SetupOverview struct {
	Active           string `json:"active"`
	HasRuntimeChoice bool   `json:"hasRuntimeChoice"`
	Pending          string `json:"pending"`
	Onboarding       bool   `json:"onboarding"`
}
type SetupController interface {
	Overview() SetupOverview
	Profile(string) (RuntimeSettings, error)
	Inspect(context.Context, RuntimeSettings) (SetupState, error)
	InspectSaved(context.Context, string) (SetupState, error)
	Catalog(context.Context, SetupRequest) ([]SetupChoice, error)
	Apply(context.Context, SetupRequest) (SetupState, error)
	Activate(context.Context, RuntimeSettings) error
	Dismiss() error
}

// SetupInstallProgress reports measured download bytes, never an estimated completion.
type SetupInstallProgress struct {
	Runtime        string `json:"runtime,omitempty"`
	ID             string `json:"id,omitempty"`
	Action         string `json:"action,omitempty"`
	State          string `json:"state,omitempty"`
	Error          string `json:"error,omitempty"`
	Code           string `json:"code,omitempty"`
	ExitCode       int    `json:"exitCode,omitempty"`
	HTTPStatus     int    `json:"httpStatus,omitempty"`
	Phase          string `json:"phase"`
	Downloaded     int64  `json:"downloaded"`
	Total          int64  `json:"total"`
	BytesPerSecond int64  `json:"bytesPerSecond"`
}
