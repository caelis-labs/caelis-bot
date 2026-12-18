package api

// QuotaWindow describes one rate-limit window within a quota group.
// RemainingPercent is always explicit (0..100) so an exhausted window is preserved.
type QuotaWindow struct {
	ID               string `json:"id,omitempty"`
	Window           string `json:"window"`
	WindowMinutes    int    `json:"windowMinutes,omitempty"`
	RemainingPercent int    `json:"remainingPercent"`
	ResetAt          string `json:"resetAt,omitempty"`
}

// QuotaGroup is one shared allowance pool reported by a model source.
type QuotaGroup struct {
	ID      string        `json:"id,omitempty"`
	Name    string        `json:"name"`
	Windows []QuotaWindow `json:"windows"`
}

// ModelSourceQuota is a bounded, privacy-safe quota snapshot for one model source.
// It omits account identifiers, credentials, credits, and raw CLI prose.
type ModelSourceQuota struct {
	Source     string       `json:"source,omitempty"`
	ObservedAt string       `json:"observedAt,omitempty"`
	Groups     []QuotaGroup `json:"groups"`
}
