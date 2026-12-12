package textchannel

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Never use the last transcript entry or a retained turn ID as live progress.
func RefreshFeedback(s api.Snapshot, accepted bool) string {
	if !accepted {
		return "暂未确认推送切换，请稍后再试。"
	}
	for _, a := range s.Approvals {
		if a.Status == "pending" && !a.HistoryOnly && (a.Available == nil || *a.Available) {
			return "已接回后续消息。有待处理的请求，请在原入口查看。"
		}
	}
	switch s.Phase {
	case "working", "sending":
		return "正在工作，后续消息会发到这里。"
	}
	if s.CanInterrupt || s.CanSteer {
		return "正在工作，后续消息会发到这里。"
	}
	if s.Connection != "ready" && s.Connection != "connected" {
		return "已接回后续消息，当前进展待确认。"
	}
	return "已接回后续消息。主 Bot 当前空闲。"
}

const ChannelHelp = "/r 或 /refresh 接回后续消息\n/status 查看进展\n/model 选择主 Bot 模型\n/stop 停止当前工作"

type ResidentSelection struct {
	Runtime   string
	Revision  uint64
	Execution api.WorkExecutionSettings
}

// ResidentControls never exposes a Worker mutation or a Runtime selector.
type ResidentControls struct {
	Current func(context.Context) (ResidentSelection, error)
	Models  func(context.Context, string) ([]api.ModelOption, error)
	Apply   func(context.Context, ResidentSelection, api.WorkExecutionSettings) error
	Running func() int
	Windows func(context.Context) []api.SubscriptionWindow
}

func (r ResidentControls) Status(ctx context.Context) string {
	work, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var lines []string
	if r.Current != nil {
		if current, err := r.Current(work); err == nil {
			lines = append(lines, "主 Bot · "+modelText(current.Execution))
			if current.Runtime == "codex" && r.Windows != nil {
				for _, window := range r.Windows(work) {
					minutes := window.Minutes
					duration := fmt.Sprintf("%d 分钟", minutes)
					if minutes%1440 == 0 {
						duration = fmt.Sprintf("%d 天", minutes/1440)
					} else if minutes%60 == 0 {
						duration = fmt.Sprintf("%d 小时", minutes/60)
					}
					lines = append(lines, fmt.Sprintf("Codex %s窗口剩余 %d%%", duration, window.Remaining))
				}
			}
		}
	}
	if r.Running != nil {
		lines = append(lines, fmt.Sprintf("运行中 Worker · %d", r.Running()))
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n" + strings.Join(lines, "\n")
}

func modelText(v api.WorkExecutionSettings) string {
	fields := []string{v.Model}
	if v.Effort != "" {
		fields = append(fields, v.Effort)
	}
	switch v.ServiceTier {
	case "priority", "fast":
		fields = append(fields, "Fast")
	case "ultrafast":
		fields = append(fields, "UltraFast")
	case "", "default", "standard":
	default:
		fields = append(fields, v.ServiceTier)
	}
	return strings.Join(fields, " · ")
}
