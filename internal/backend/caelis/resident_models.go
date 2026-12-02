package caelis

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/updates"
)

var errResidentACPUnavailable = errors.New("此 Caelis 服务不支持将 ACP 模型用于 Bot 对话。请更新 Caelis 运行时后再选择。")
var errResidentExecutionIncompatible = errors.New("此 Bot 对话的自定义执行配置无法用于 ACP 模型。当前模型和历史已保留。")

func isACPSelector(model string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "acp:")
}

// The existing public profile capabilities predate ACP MCP declaration relay.
// v0.92.0 was the first release with the ACP Session MCP contract.
func supportsResidentACP(info wire.ServerInfo) bool {
	order, err := updates.CompareVersions(value(info.DistributionVersion), "0.92.0")
	return err == nil && order >= 0 && slices.Contains(info.Capabilities, atomicCapabilities) &&
		slices.Contains(info.Capabilities, residentToolSetsCapability)
}

// CheckResidentModel gates explicit conversation selection before Bot writes its preference.
// Worker catalog and model admission use their existing independent path.
func CheckResidentModel(ctx context.Context, settings api.RuntimeSettings, model string) error {
	if !isACPSelector(model) {
		return nil
	}
	host, err := setupClient(ctx, settings)
	if err != nil {
		return err
	}
	defer host.http.CloseIdleConnections()
	return host.checkResidentModel(model)
}

func (c *client) checkResidentModel(model string) error {
	if isACPSelector(model) && !c.residentACP {
		return errResidentACPUnavailable
	}
	return nil
}

// The previous Bot explicitly selected Core's ordinary environment and shell
// defaults. Other, genuinely customized execution bindings are never dropped.
func hasDefaultResidentExecution(cfg *wire.ExecutionConfig) bool {
	if cfg == nil {
		return true
	}
	env, shell := cfg.Environment, cfg.Shell
	return (env == nil || ((env.Inherit == nil || *env.Inherit) && len(env.Set) == 0 && len(env.Unset) == 0)) &&
		(shell == nil || (!value(shell.Login) && value(shell.Path) == ""))
}
