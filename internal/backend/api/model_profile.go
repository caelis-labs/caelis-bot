package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ModelProfile is one stable catalog identity with its resolved native model
// and selectable options. The ID is opaque to callers. Only the target host
// resolves it to execution settings.
type ModelProfile struct {
	ID          string      `json:"id"`
	DisplayName string      `json:"displayName"`
	Harness     string      `json:"harness"`
	Model       ModelOption `json:"model"`
}

func WorkerProfileID(harness, model string) string {
	prefix := harness
	if harness != "codex" && harness != "caelis" {
		prefix = "acp:" + harness
	}
	return prefix + ":v2:" + base64.RawURLEncoding.EncodeToString([]byte(model))
}

func splitWorkerProfile(profile string) (harness, selector string) {
	first, rest, ok := strings.Cut(profile, ":")
	if !ok {
		return "", ""
	}
	if first == "acp" {
		harness, rest, ok = strings.Cut(rest, ":")
		if !ok || !validProfileSource(harness) || harness == "codex" || harness == "caelis" {
			return "", ""
		}
	} else if first == "codex" || first == "caelis" {
		harness = first
	} else {
		return "", ""
	}
	return harness, rest
}

func validProfileSource(s string) bool {
	return len(s) > 0 && len(s) <= 32 && s[0] >= 'a' && s[0] <= 'z' && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-')
	}) < 0
}

// WorkerProfileTarget decodes an exact selector without consulting discovery.
func WorkerProfileTarget(profile string) (harness, model string) {
	harness, selector := splitWorkerProfile(profile)
	if harness == "" || !strings.HasPrefix(selector, "v2:") || len(selector) > 2048 {
		return "", ""
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimPrefix(selector, "v2:"))
	model = string(data)
	if err != nil || !utf8.ValidString(model) || strings.TrimSpace(model) == "" || strings.IndexFunc(model, unicode.IsControl) >= 0 {
		return "", ""
	}
	return harness, model
}

func WorkerProfileHarness(profile string) string {
	if harness, _ := WorkerProfileTarget(profile); harness != "" {
		return harness
	}
	harness, selector := splitWorkerProfile(profile)
	if _, err := hex.DecodeString(selector); len(selector) != 16 || err != nil {
		return ""
	}
	return harness
}

// Match old opaque IDs against a model already known to the owner. The hash
// cannot resolve an unsaved selector by itself.
func WorkerProfileMatches(profile, harness, model string) bool {
	if strings.TrimSpace(model) == "" {
		return false
	}
	if profile == WorkerProfileID(harness, model) {
		return true
	}
	return profile == LegacyWorkerProfileID(harness, model)
}

// LegacyWorkerProfileID is the opaque handle accepted by pre-v2 Worker peers.
func LegacyWorkerProfileID(harness, model string) string {
	prefix, _ := strings.CutSuffix(WorkerProfileID(harness, ""), ":v2:")
	sum := sha256.Sum256([]byte(harness + "\x00" + model))
	return prefix + ":" + hex.EncodeToString(sum[:8])
}

type WorkerModelProfileCatalog interface {
	WorkerModelProfiles(context.Context, string) ([]ModelProfile, error)
}

// ErrScopedModelProfilesUnsupported means the peer has no bounded catalog query.
var ErrScopedModelProfilesUnsupported = errors.New("the target does not support scoped model catalogs")

type ModelProfileQuery struct {
	Source  string `json:"source,omitempty"`
	Refresh bool   `json:"refresh,omitempty"`
}

// DelegateDefault describes a new task with both profile and effort omitted.
// An empty effort is intentionally left to the runtime.
type DelegateDefault struct {
	Status  string `json:"status"`
	Profile string `json:"profile,omitempty"`
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
}

type ModelProfileSource struct {
	DelegateDefault *DelegateDefault  `json:"delegateDefault,omitempty"`
	Quota           *ModelSourceQuota `json:"quota,omitempty"`
	Source          string            `json:"source"`
	Name            string            `json:"name"`
	Status          string            `json:"status"`
	UpdatedAt       string            `json:"updatedAt,omitempty"`
	Stale           bool              `json:"stale,omitempty"`
	Refreshing      bool              `json:"refreshing,omitempty"`
	Count           int               `json:"count"`
}

type ModelProfileListing struct {
	Profiles []ModelProfile       `json:"profiles"` // Contiguous groups in Sources order.
	Sources  []ModelProfileSource `json:"sources"`
}

type WorkerModelProfileQuery interface {
	QueryWorkerModelProfiles(context.Context, string, ModelProfileQuery) (ModelProfileListing, error)
}

type WorkerProfileResolver interface {
	ResolveWorkerProfile(context.Context, string) (string, WorkExecutionSettings, error)
}

var WorkerHarnesses = [...]string{"codex", "caelis", "antigravity"}

func SupportedWorkerHarness(harness string) bool {
	for _, value := range WorkerHarnesses {
		if harness == value {
			return true
		}
	}
	return false
}
