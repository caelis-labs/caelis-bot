package acp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/runtimeenv"
)

const maxUsageOutputBytes = 1 << 20

var (
	errQuotaUnsupported = errors.New("quota read is unsupported for this agent")
	errQuotaUnavailable = errors.New("quota information is unavailable")
)

type cappedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.limit {
		b.overflow = true
		return len(p), nil
	}
	return b.buf.Write(p)
}

// SupportsQuota reports whether this host-registered agent supports official quota reads.
func SupportsQuota(agent Agent) bool {
	return agent.ID == Antigravity && agent.nativeWorkspaceDiscovery
}

// ReadAntigravityQuota queries the official `agy usage --json` command and parses
// only structured command.data fields without parsing human-readable text.
func ReadAntigravityQuota(ctx context.Context, agent Agent) (*api.ModelSourceQuota, error) {
	if !SupportsQuota(agent) {
		return nil, errQuotaUnsupported
	}
	path, err := agent.binary()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, "usage", "--json")
	runtimeenv.BackgroundCommand(cmd)
	cmd.Env = runtimeenv.Clean(os.Environ())
	cmd.WaitDelay = 2 * time.Second
	out := &cappedBuffer{limit: maxUsageOutputBytes}
	cmd.Stdout = out
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	if out.overflow {
		return nil, errQuotaUnavailable
	}
	return parseAntigravityUsage(out.buf.Bytes(), time.Now())
}

type agyUsagePayload struct {
	Status  string `json:"status"`
	Command *struct {
		Name string `json:"name"`
		Data *struct {
			Groups []struct {
				Name    string `json:"name"`
				Buckets []struct {
					ID                string   `json:"id"`
					Window            string   `json:"window"`
					RemainingFraction *float64 `json:"remaining_fraction"`
					ResetTime         string   `json:"reset_time"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

func parseAntigravityUsage(raw []byte, now time.Time) (*api.ModelSourceQuota, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errQuotaUnavailable
	}
	var payload agyUsagePayload
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if err := dec.Decode(&payload); err != nil {
		return nil, errQuotaUnavailable
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errQuotaUnavailable
	}
	if payload.Status != "SUCCESS" || payload.Command == nil || payload.Command.Name != "usage" || payload.Command.Data == nil {
		return nil, errQuotaUnavailable
	}
	groups := make([]api.QuotaGroup, 0, len(payload.Command.Data.Groups))
	for _, g := range payload.Command.Data.Groups {
		groupName := cleanQuotaText(g.Name, 128)
		if groupName == "" {
			continue
		}
		type indexedWindow struct {
			index  int
			window api.QuotaWindow
		}
		seenIDs := make(map[string]bool, len(g.Buckets))
		collected := make([]indexedWindow, 0, len(g.Buckets))
		for i, b := range g.Buckets {
			if b.RemainingFraction == nil {
				continue
			}
			f := *b.RemainingFraction
			if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > 1 {
				continue
			}
			window := cleanQuotaText(b.Window, 32)
			if window == "" {
				continue
			}
			var resetAt string
			if rawReset := strings.TrimSpace(b.ResetTime); rawReset != "" {
				parsed, err := time.Parse(time.RFC3339Nano, rawReset)
				if err != nil || !parsed.After(now) {
					continue
				}
				resetAt = parsed.UTC().Format(time.RFC3339)
			}
			id := cleanQuotaText(b.ID, 64)
			if id != "" {
				if seenIDs[id] {
					continue
				}
				seenIDs[id] = true
			}
			remaining := int(math.Round(f * 100))
			if remaining < 0 {
				remaining = 0
			} else if remaining > 100 {
				remaining = 100
			}
			collected = append(collected, indexedWindow{
				index: i,
				window: api.QuotaWindow{
					ID:               id,
					Window:           window,
					WindowMinutes:    parseWindowMinutes(window),
					RemainingPercent: remaining,
					ResetAt:          resetAt,
				},
			})
		}
		if len(collected) == 0 {
			continue
		}
		slices.SortStableFunc(collected, func(a, b indexedWindow) int {
			am, bm := a.window.WindowMinutes, b.window.WindowMinutes
			if (am > 0) != (bm > 0) {
				if am > 0 {
					return -1
				}
				return 1
			}
			if am > 0 && am != bm {
				return cmp.Compare(am, bm)
			}
			return cmp.Compare(a.index, b.index)
		})
		windows := make([]api.QuotaWindow, len(collected))
		for i, item := range collected {
			windows[i] = item.window
		}
		groups = append(groups, api.QuotaGroup{
			Name:    groupName,
			Windows: windows,
		})
	}
	if len(groups) == 0 {
		return nil, errQuotaUnavailable
	}
	return &api.ModelSourceQuota{
		Source:     Antigravity,
		ObservedAt: now.UTC().Format(time.RFC3339),
		Groups:     groups,
	}, nil
}

func parseWindowMinutes(window string) int {
	lower := strings.ToLower(window)
	switch lower {
	case "weekly":
		return 10080
	case "daily":
		return 1440
	}
	if len(lower) < 2 {
		return 0
	}
	unit := lower[len(lower)-1]
	n, err := strconv.Atoi(lower[:len(lower)-1])
	if err != nil || n <= 0 || n > 100000 {
		return 0
	}
	switch unit {
	case 'm':
		return n
	case 'h':
		return n * 60
	case 'd':
		return n * 1440
	default:
		return 0
	}
}

func cleanQuotaText(raw string, maxRunes int) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !utf8.ValidString(trimmed) || utf8.RuneCountInString(trimmed) > maxRunes {
		return ""
	}
	if strings.IndexFunc(trimmed, unicode.IsControl) >= 0 {
		return ""
	}
	return trimmed
}
