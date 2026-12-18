package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"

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
	Command struct {
		Name string `json:"name"`
		Data struct {
			Groups []struct {
				Name    string          `json:"name"`
				Buckets json.RawMessage `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

func parseAntigravityUsage(raw []byte, now time.Time) (*api.ModelSourceQuota, error) {
	var payload agyUsagePayload
	if json.Unmarshal(raw, &payload) != nil || payload.Status != "SUCCESS" || payload.Command.Name != "usage" {
		return nil, errQuotaUnavailable
	}
	pool := api.QuotaGroup{Name: "Gemini Models"}
	for _, g := range payload.Command.Data.Groups {
		if strings.TrimSpace(g.Name) != pool.Name {
			continue
		}
		var buckets []json.RawMessage
		if json.Unmarshal(g.Buckets, &buckets) != nil {
			continue
		}
		for _, rawBucket := range buckets {
			var b struct {
				Window    string   `json:"window"`
				Remaining *float64 `json:"remaining_fraction"`
				Reset     string   `json:"reset_time"`
			}
			if json.Unmarshal(rawBucket, &b) != nil || b.Remaining == nil || *b.Remaining < 0 || *b.Remaining > 1 {
				continue
			}
			pool.Windows = append(pool.Windows, api.QuotaWindow{
				Window: strings.TrimSpace(b.Window), RemainingPercent: int(math.Round(*b.Remaining * 100)), ResetAt: strings.TrimSpace(b.Reset),
			})
		}
	}
	quota := api.ModelSourceQuota{Source: Antigravity, ObservedAt: now.UTC().Format(time.RFC3339), Groups: []api.QuotaGroup{pool}}
	if summary := quota.SummaryFor(Antigravity, now); summary != nil {
		return summary, nil
	}
	return nil, errQuotaUnavailable
}
