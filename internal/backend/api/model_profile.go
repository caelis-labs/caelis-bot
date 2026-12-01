package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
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
	sum := sha256.Sum256([]byte(harness + "\x00" + model))
	hash := hex.EncodeToString(sum[:8])
	if harness == "antigravity" {
		return "acp:" + harness + ":" + hash
	}
	return harness + ":" + hash
}

func WorkerProfileHarness(profile string) string {
	first, rest, ok := strings.Cut(profile, ":")
	if !ok {
		return ""
	}
	harness := first
	if first == "acp" {
		harness, rest, ok = strings.Cut(rest, ":")
		if !ok || harness != "antigravity" {
			return ""
		}
	} else if first != "codex" && first != "caelis" {
		return ""
	}
	if len(rest) != 16 {
		return ""
	}
	if _, err := hex.DecodeString(rest); err != nil {
		return ""
	}
	return harness
}

type WorkerModelProfileCatalog interface {
	WorkerModelProfiles(context.Context, string) ([]ModelProfile, error)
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
