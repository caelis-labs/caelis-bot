package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/markdownfile"
)

type nativeThread struct {
	ID             string       `json:"id"`
	ParentThreadID string       `json:"parentThreadId"`
	Turns          []nativeTurn `json:"turns"`
	Status         struct {
		Type string `json:"type"`
	} `json:"status"`
	readState json.RawMessage // Sidecar of thread/read, absent on older peers.
}
type nativeTurn struct {
	ID          string       `json:"id"`
	Status      string       `json:"status"`
	Items       []nativeItem `json:"items"`
	Error       *turnError   `json:"error"`
	StartedAt   *int64       `json:"startedAt"`
	CompletedAt *int64       `json:"completedAt"`
	DurationMS  *int64       `json:"durationMs"`
}
type nativeInput struct {
	Type         string `json:"type"`
	Text         string `json:"text,omitempty"`
	TextElements []any  `json:"text_elements,omitempty"`
	Path         string `json:"path,omitempty"`
	Name         string `json:"name,omitempty"`
}
type nativeChange struct {
	Path        string          `json:"path"`
	Diff        string          `json:"diff"`
	Kind        json.RawMessage `json:"kind"`
	diffOmitted bool
}

const fileChangeDiffLimit = 64 << 10

func boundChangeDiffs(changes []nativeChange) {
	for i := range changes {
		if len(changes[i].Diff) > fileChangeDiffLimit {
			changes[i].Diff = ""
			changes[i].diffOmitted = true
		}
	}
}

type nativeToolText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type nativeItem struct {
	ID             string          `json:"id"`
	Type           string          `json:"type"`
	Text           string          `json:"text"`
	ClientID       string          `json:"clientId"`
	Content        []nativeInput   `json:"content"`
	Status         string          `json:"status"`
	Phase          string          `json:"phase"`
	Summary        []string        `json:"summary"`
	Delivery       string          `json:"delivery"`
	Command        string          `json:"command"`
	CommandActions []commandAction `json:"commandActions"`
	WebAction      *struct {
		Type string `json:"type"`
	} `json:"action"`
	Cwd               string           `json:"cwd"`
	Output            string           `json:"aggregatedOutput"`
	ExitCode          *int             `json:"exitCode"`
	Changes           []nativeChange   `json:"changes"`
	Server            string           `json:"server"`
	Tool              string           `json:"tool"`
	Arguments         json.RawMessage  `json:"arguments"`
	Result            json.RawMessage  `json:"result"`
	Error             json.RawMessage  `json:"error"`
	ContentItems      []nativeToolText `json:"contentItems"`
	Path              string           `json:"path"`
	SavedPath         string           `json:"savedPath"`
	AgentThreadID     string           `json:"agentThreadId"`
	ActivityKind      string           `json:"kind"`
	ReceiverThreadIDs []string         `json:"receiverThreadIds"`
	Questions         []struct {
		Title   string   `json:"title"`
		Options []string `json:"options"`
	} `json:"questions"`
}

func terminal(status string) bool {
	return status == "completed" || status == "failed" || status == "interrupted"
}
func (s *Session) applyTurn(thread string, turn nativeTurn, history bool) {
	if turn.ID == "" {
		return
	}
	if terminal(s.runs[turn.ID]) && !terminal(turn.Status) {
		return
	}
	if !history && turn.Status == "inProgress" && !terminal(s.runs[turn.ID]) {
		s.binding.AsyncAdmission.begin(turn.ID)
		_ = s.save()
	}
	_, knownTurn := s.runs[turn.ID]
	s.runs[turn.ID] = turn.Status
	for id, source := range s.binding.HostReportTurns {
		if source.Thread == s.binding.ThreadID && source.Turn == turn.ID {
			s.rememberHostReportTurn(id, turn.ID, turn.Status)
		}
	}
	if (!knownTurn && !terminal(turn.Status)) || s.lastTurn == "" || turn.Status == "inProgress" || history {
		s.lastTurn = turn.ID
	}
	anchors := imageReplyAnchors(turn)
	// A terminal summary read is not itself a new publication. An exact
	// pending input proves we're reading back the ongoing dispatch, not old
	// history. Otherwise require a native completion time for new rows.
	originalReadback := false
	if history && s.binding.Pending != nil {
		pending := s.binding.Pending
		originalReadback = pending.TurnID == turn.ID
		for _, item := range turn.Items {
			if item.Type == "userMessage" && item.ClientID == pending.ID {
				originalReadback = true
				break
			}
		}
	}
	for _, item := range turn.Items {
		if history && terminal(turn.Status) && item.Type == "agentMessage" {
			// A recovered summary can lag live deltas from this owner. A shorter
			// summary does not prove that the already shown item completed.
			if index, ok := s.items[opaque(turn.ID, item.ID)]; ok {
				seen := chatItemText(s.state.Items[index])
				if strings.HasPrefix(seen, item.Text) && len(seen) > len(item.Text) {
					continue
				}
			}
		}
		key := opaque(turn.ID, item.ID)
		_, alreadyObserved := s.items[key]
		s.applyTurnItem(thread, turn.ID, item, terminal(turn.Status), history)
		if index, ok := s.items[key]; history && !originalReadback && !alreadyObserved && ok {
			row := &s.state.Items[index]
			if row.Kind == "assistant" || row.Kind == "tool" {
				if turn.CompletedAt != nil && *turn.CompletedAt > 0 && *turn.CompletedAt <= math.MaxInt64/1_000_000 {
					row.SeenAt = time.Unix(*turn.CompletedAt, 0).UnixMicro()
				} else {
					row.ChatHistoryOnly = true
				}
			}
		}
		if before := anchors[item.ID]; before != "" {
			if index, ok := s.items[opaque(turn.ID, item.ID)]; ok && s.state.Items[index].ImageOutput != nil {
				s.state.Items[index].BeforeItem = before
			}
		}
	}
	s.orderTurnItems(turn.ID, turn.Items)
	if turn.Status == "inProgress" {
		s.run = turn.ID
		s.state.Phase = "working"
	}
	if terminal(turn.Status) {
		if s.binding.CapacityStopThread == s.binding.ThreadID && s.binding.CapacityStopTurn == turn.ID {
			s.binding.CapacityStopStatus = turn.Status
			s.markStopTerminalSavePendingLocked("bot")
			_ = s.save()
		}
		// A steered response can leave an agentMessage without item/completed.
		// The turn is over, but neither the text nor the task outcome is a failure.
		for _, index := range s.items {
			if s.state.Items[index].TurnKey == opaque(turn.ID) && s.state.Items[index].Kind == "assistant" && s.state.Items[index].Status == "inProgress" {
				s.state.Items[index].Status = "incomplete"
			}
		}
		if s.run == turn.ID {
			s.run = ""
		}
		if !history && s.run == "" && s.lastTurn == turn.ID {
			s.state.Phase = turn.Status
			if turn.Error != nil {
				s.applyFailure(*turn.Error)
			} else if s.state.Message == nativeCapacityWaitMessage {
				s.state.Message = ""
			}
		}
		if turn.Status == "interrupted" || turn.Status == "failed" {
			// A turn terminal is authoritative, but not an individual tool receipt.
			for key, native := range s.nativeItems {
				if key == opaque(turn.ID, native.ID) && !terminal(native.Status) {
					if index, ok := s.items[key]; ok && s.state.Items[index].Kind == "activity" {
						s.state.Items[index].Status = "unconfirmed"
					}
				}
			}
		}
		for id, p := range s.prompts {
			if p.thread == s.binding.ThreadID && p.turn == turn.ID {
				p.view.Status = "resolved"
				s.replacePrompt(id, p.view)
				delete(s.prompts, id)
				delete(s.promptHandles, string(p.id))
			}
		}
	}
}
func (s *Session) applyItem(thread, run string, item nativeItem, complete bool) {
	s.applyTurnItem(thread, run, item, complete, false)
}

func (s *Session) applyTurnItem(thread, run string, item nativeItem, complete, history bool) {
	if item.ID == "" {
		return
	}
	key := opaque(run, item.ID)
	old, existed := s.nativeItems[key]
	if existed && terminal(old.Status) && !complete {
		return
	}
	if complete && item.Status == "" {
		item.Status = "completed"
	}
	// Retain identities and current activity only; raw tool data belongs to Runtime.
	item.Arguments, item.Result, item.Error, item.Summary = nil, nil, nil, nil
	item.Output = ""
	boundChangeDiffs(item.Changes)
	s.nativeItems[key] = item
	view := api.Item{ChatOwner: opaque("codex", thread), TurnKey: opaque(run), ID: key, Status: item.Status, Artifacts: []api.Artifact{}}
	view.Activity = itemActivity(item)
	if view.Activity != nil && view.Status == "" {
		view.Status = "inProgress"
	}
	switch item.Type {
	case "userMessage":
		view.Kind = "user"
		view.RequestID = item.ClientID
		if s.binding.CapacityStopThread == s.binding.ThreadID && s.binding.CapacityStopRequest == item.ClientID {
			s.binding.CapacityStopTurn = run
			s.binding.CapacityStopAccepted = true
		}
		var text []string
		for index, part := range item.Content {
			if part.Type == "text" {
				value := part.Text
				if n := s.binding.ContextInputs[item.ClientID]; index == 0 && n > 0 {
					if len(value) >= n {
						value = value[n:]
					} else {
						value = ""
					}
				}
				if strings.HasPrefix(value, "[用户附件：") {
					value = strings.SplitN(value, "\n", 2)[0]
				}
				text = append(text, value)
			} else if part.Type == "skill" || part.Type == "mention" {
				text = append(text, "引用："+part.Name)
			} else if part.Path != "" {
				text = append(text, "附件："+filepath.Base(part.Path))
			}
		}
		view.Text = strings.Join(text, "\n")
		if caption, ok := s.binding.UploadCaptions[item.ClientID]; ok {
			view.Text = caption
		}
		if s.binding.HostReports[item.ClientID] {
			view.Kind = "hostNotice"
			s.rememberHostReportTurn(item.ClientID, run, s.runs[run])
		}
		if _, scheduled := s.binding.Scheduled[item.ClientID]; scheduled || legacyWakeID.MatchString(item.ClientID) {
			if s.binding.Scheduled == nil {
				s.binding.Scheduled = map[string]string{}
			}
			view.Kind = "activation"
			s.binding.Scheduled[item.ClientID] = run
		}
		if p := s.binding.Pending; p != nil && p.ID == item.ClientID {
			s.state.LastReceipt = api.Receipt{ID: p.ID, Outcome: "accepted"}
			receipt := s.state.LastReceipt
			s.binding.LastReceipt = &receipt
			s.binding.LastReceiptOwner = view.ChatOwner
			s.binding.Pending = nil
			s.binding.Context.Resolve(item.ClientID, "accepted")
			if s.save() != nil {
				s.state.Message = "已收到发送回执，但本地记录保存失败"
			}
		}
	case "agentMessage":
		view.Kind = "assistant"
		view.Text = item.Text
		if item.Phase == "commentary" || item.Phase == "final_answer" {
			view.WorkerPhase = item.Phase
		}
		if item.Delivery == "async" && len(item.Questions) > 0 {
			view.AsyncCallID = item.ID
			view.AsyncExpiresAt = s.binding.AsyncAdmission.expiry(run)
			for _, q := range item.Questions {
				view.AsyncQuestions = append(view.AsyncQuestions, api.AsyncQuestion{Title: q.Title, Options: append([]string(nil), q.Options...)})
			}
		}
		if complete {
			s.projectChatLinks(&view, history)
		}
	case "plan":
		view.Kind = "activity"
		view.Text = "计划"
		view.Details = item.Text
	case "commandExecution":
		view.Kind = "activity"
		view.Text = "运行命令"
		view.Details = item.Command + "\n位置：" + item.Cwd
		if complete {
			view.Details += "\n" + item.Output
			if item.ExitCode != nil {
				view.Details += fmt.Sprintf("\n退出码：%d", *item.ExitCode)
			}
		}
	case "fileChange":
		view.Kind = "activity"
		view.Text = "更新文件"
		for _, change := range item.Changes {
			view.Details += change.Path + "\n" + change.Diff + "\n"
			if complete && item.Status == "completed" {
				s.addArtifact(&view, change.Path)
			}
		}
	case "mcpToolCall", "dynamicToolCall":
		view.Kind = "activity"
		view.Text = "使用 " + item.Tool
		if item.Server != "" {
			view.Text = "使用 " + item.Server + " · " + item.Tool
		}
		view.Details = string(item.Arguments)
		if complete {
			view.Details += "\n" + string(item.Result)
			if len(item.Error) > 0 && string(item.Error) != "null" {
				view.Details += "\n" + string(item.Error)
			}
		}
	case "collabAgentToolCall":
		view.Kind = "activity"
		view.Text = "协作处理"
		view.Details = item.Tool
		for _, id := range item.ReceiverThreadIDs {
			s.rememberChild(id)
		}
	case "imageGeneration":
		view.Kind = "activity"
		view.Text = "处理图片"
		if complete && item.Status == "completed" {
			s.projectImageOutput(thread, &view, item.SavedPath)
		}
		// A later partial history item cannot replace an observed result.
		if index, ok := s.items[key]; ok && view.ImageOutput == nil && s.state.Items[index].ImageOutput != nil {
			return
		}
	case "imageView":
		view.Kind = "activity"
		view.Text = "处理图片"
		if complete {
			s.addArtifact(&view, item.Path)
		}
	case "webSearch":
		view.Kind = "activity"
		view.Text = "搜索资料"
	case "contextCompaction":
		view.Kind = "activity"
		view.Text = "整理对话上下文"
	case "subAgentActivity":
		s.rememberChild(item.AgentThreadID)
		view.Kind = "activity"
		view.Text = "协作处理"
		view.Details = item.ActivityKind
	case "reasoning", "hookPrompt", "functionCallOutput":
		return
	default:
		view.Kind = "activity"
		view.Text = "处理任务"
	}
	view.Details = ""
	// Only a scoped native response/notification establishes input ownership.
	// Retained display items are never relabeled when binding.ThreadID changes.
	if view.Kind == "user" && thread != "" && run != "" && view.RequestID != "" {
		if s.inputSources == nil {
			s.inputSources = map[string]api.InputSource{}
		}
		source := api.InputSource{ChatOwner: view.ChatOwner, RuntimeOwner: opaque("codex", thread), TurnKey: view.TurnKey, RequestID: view.RequestID}
		if old, exists := s.inputSources[key]; exists && old != source {
			source = api.InputSource{} // conflicting identities remain unproven
		}
		s.inputSources[key] = source
	}
	if index, ok := s.items[key]; ok {
		prior := s.state.Items[index]
		view.BeforeItem, view.SeenAt = prior.BeforeItem, prior.SeenAt
		view.ChatHistoryOnly = prior.ChatHistoryOnly
		s.state.Items[index] = view
	} else {
		s.items[key] = len(s.state.Items)
		s.state.Items = append(s.state.Items, view)
	}
}

// orderTurnItems keeps items present in an authoritative turn payload in that
// turn's native sequence when an earlier item (such as commentary) is recovered
// after a later item (such as the final answer) was already observed.
func (s *Session) orderTurnItems(turnID string, items []nativeItem) {
	if len(items) < 2 {
		return
	}
	desired := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	positions := make([]int, 0, len(items))
	for _, item := range items {
		if item.ID == "" {
			continue
		}
		key := opaque(turnID, item.ID)
		if seen[key] {
			continue
		}
		pos, ok := s.items[key]
		if !ok {
			continue
		}
		seen[key] = true
		desired = append(desired, key)
		positions = append(positions, pos)
	}
	if len(positions) < 2 || slices.IsSorted(positions) {
		return
	}
	ordered := make([]api.Item, len(desired))
	for i, key := range desired {
		ordered[i] = s.state.Items[s.items[key]]
	}
	slices.Sort(positions)
	for i, pos := range positions {
		s.state.Items[pos] = ordered[i]
		s.items[desired[i]] = pos
	}
}

// A generated temporary file outside Work can be cited only after a native
// activity has already registered this exact file as an owned Artifact. A
// model-written path by itself cannot grant the handle.
func (s *Session) boundTempArtifact(path string) bool {
	path = filepath.Clean(path)
	inside := func(candidate string) bool {
		for _, root := range []string{os.TempDir(), "/private/tmp", "/tmp"} {
			canonical, err := filepath.EvalSymlinks(root)
			if err != nil {
				canonical = root
			}
			for _, base := range []string{root, canonical} {
				rel, err := filepath.Rel(base, candidate)
				if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					return true
				}
			}
		}
		return false
	}
	if !inside(path) {
		return false
	}
	file, ok := markdownfile.RegularFile(path)
	if !ok || s.artifacts[opaque("artifact", path)] != file {
		return false
	}
	real, err := filepath.EvalSymlinks(file)
	return err == nil && inside(real)
}

func (s *Session) addArtifact(view *api.Item, path string) {
	if path == "" {
		return
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(s.opts.Directory, path)
	}
	path = filepath.Clean(path)
	file, ok := markdownfile.RegularFile(path)
	if !ok {
		return
	}
	id := opaque("artifact", path)
	if s.registerArtifact(id, file) {
		view.Artifacts = append(view.Artifacts, api.Artifact{ID: id, Name: filepath.Base(path)})
	}
}

func (s *Session) registerArtifact(id, file string) bool {
	if s.binding.Artifacts == nil {
		s.binding.Artifacts = map[string]string{}
	}
	if s.binding.Artifacts[id] != file {
		previous, hadPrevious := s.binding.Artifacts[id]
		s.binding.Artifacts[id] = file
		if s.opts.StateFile != "" {
			if err := s.save(); err != nil {
				if hadPrevious {
					s.binding.Artifacts[id] = previous
				} else {
					delete(s.binding.Artifacts, id)
				}
				return false
			}
		}
	}
	s.artifacts[id] = file
	return true
}

func (s *Session) applyEvent(event Notification) {
	s.observeContinuity(event)
	if len(event.RequestID) > 0 {
		s.addPrompt(event)
		return
	}
	// Select the native method before decoding its payload. Same-named fields
	// (notably error) have different types in unrelated notifications.
	switch event.Method {
	case "bot/projection/omitted":
		s.residentSyncNeeded = true
		var notice struct {
			Method    string          `json:"method"`
			RequestID json.RawMessage `json:"requestId"`
		}
		_ = json.Unmarshal(event.Params, &notice)
		if len(notice.RequestID) > 0 && string(notice.RequestID) != "null" {
			// Keep the native request pending. No response/choice can be inferred
			// from an omitted authority payload; other controls remain available.
			s.state.Message = "有一项原生请求暂时无法显示；Bot 仍在线，请在 Runtime 核对原请求。"
		} else {
			s.state.Message = "最近消息暂时未同步；连接可用，将自动重试"
		}
		s.recoverUnresolvedChildren(s.client, s.epoch)
		return
	case "account/login/completed":
		var n struct {
			LoginID string `json:"loginId"`
			Success bool   `json:"success"`
		}
		if s.decodeEvent(event, &n, false) && n.LoginID != "" {
			if n.LoginID == s.loginID {
				s.loginCompleted(n.Success)
			} else if s.loginStarting {
				s.earlyLogin[n.LoginID] = n.Success
			}
		}
		return
	case "mcpServer/startupStatus/updated", "mcpServer/oauthLogin/completed", "windowsSandbox/setupCompleted":
		s.componentEvent(event)
		return
	case "thread/readState/changed":
		var n struct {
			ThreadID  string          `json:"threadId"`
			ReadState json.RawMessage `json:"readState"`
		}
		if s.decodeEvent(event, &n, false) {
			s.markResidentReadLocked(n.ThreadID, n.ReadState)
			s.workerReadChangedLocked(n.ThreadID, n.ReadState)
		}
		return
	case "thread/status/changed":
		// This notification is global to initialized clients. Treat it only
		// as a wakeup: thread/read must still establish execution and receipt
		// facts before an unsubscribed worker is observed again.
		var n struct {
			ThreadID string `json:"threadId"`
			Status   struct {
				Type string `json:"type"`
			} `json:"status"`
		}
		if s.decodeEvent(event, &n, false) && n.Status.Type == "active" && s.children[n.ThreadID] {
			s.childRevision[n.ThreadID]++
			s.childRetireSeq[n.ThreadID]++
			if !s.childWatching[n.ThreadID] {
				s.childWatching[n.ThreadID] = true
				go s.recoverChild(s.client, s.epoch, n.ThreadID)
			}
		}
		return
	case "thread/started":
		var n struct {
			Thread struct {
				ID     string `json:"id"`
				Parent string `json:"parentThreadId"`
			} `json:"thread"`
		}
		if s.decodeEvent(event, &n, false) && s.ownsThread(n.Thread.Parent) {
			s.rememberChild(n.Thread.ID)
		}
		return
	case "item/autoApprovalReview/started", "item/autoApprovalReview/completed":
		s.applyReview(event)
		return
	case "thread/tokenUsage/updated":
		s.applyUsage(event)
		return
	case "turn/started", "turn/completed", "item/started", "item/completed",
		"item/agentMessage/delta", "item/plan/delta", "item/commandExecution/outputDelta",
		"item/reasoning/summaryTextDelta", "item/reasoning/summaryPartAdded",
		"item/mcpToolCall/progress", "serverRequest/resolved", "error", "thread/closed", "thread/deleted", "account/updated":
		// Consumed below, with only this method's fields.
	case "account/rateLimits/updated",
		"item/reasoning/textDelta",
		"turn/diff/updated", "turn/plan/updated", "skills/changed", "thread/name/updated":
		return // Native metadata has no Bot presentation or lifecycle effect.
	default:
		s.logEvent(event, "notification_ignored", "unconsumed notification; no execution state changed")
		return
	}
	var target struct {
		ThreadID string `json:"threadId"`
		TurnID   string `json:"turnId"`
		ItemID   string `json:"itemId"`
	}
	if !s.decodeEvent(event, &target, false) {
		return
	}
	if target.ThreadID != "" && target.ThreadID != s.binding.ThreadID {
		if s.children[target.ThreadID] {
			s.childEvent(event, target.ThreadID, target.TurnID)
		}
		return
	}
	switch event.Method {
	case "item/reasoning/summaryTextDelta", "item/reasoning/summaryPartAdded":
		return // Public summaries are shown in the separate Worker window.

	case "turn/started", "turn/completed":
		var n struct {
			Turn nativeTurn `json:"turn"`
		}
		if s.decodeEvent(event, &n, true) {
			if event.Method == "turn/started" && target.ThreadID == s.binding.ThreadID && !terminal(s.runs[n.Turn.ID]) {
				if s.usageTurn != n.Turn.ID {
					s.usage = api.ContextUsage{}
					s.usageReason = "awaiting_token_usage"
				}
				s.usageTurn = n.Turn.ID
			}
			if n.Turn.Error != nil {
				s.logEvent(event, "turn_failed", diagnosticlog.Reason(n.Turn.Error.Message))
			}
			s.applyTurn(target.ThreadID, n.Turn, false)
		}
	case "item/started", "item/completed":
		if terminal(s.runs[target.TurnID]) {
			if event.Method == "item/completed" {
				var n struct {
					Item nativeItem `json:"item"`
				}
				if s.decodeEvent(event, &n, false) {
					if n.Item.Status == "failed" {
						s.logEvent(event, "tool_failed", "native tool failed; execution remains runtime-owned")
					}
					if n.Item.Type == "imageGeneration" && s.runs[target.TurnID] != "" {
						s.applyItem(target.ThreadID, target.TurnID, n.Item, true)
						s.positionLateImage(target.TurnID, n.Item.ID)
					}
					// Reconcile only a known assistant item of the terminal turn.
					if index, ok := s.items[opaque(target.TurnID, n.Item.ID)]; ok && n.Item.Type == "agentMessage" && s.state.Items[index].Kind == "assistant" {
						seen := chatItemText(s.state.Items[index])
						if strings.HasPrefix(seen, n.Item.Text) && len(seen) > len(n.Item.Text) {
							n.Item.Text = seen
						}
						s.applyItem(target.ThreadID, target.TurnID, n.Item, true)
					}
				}
			}
			return
		}
		var n struct {
			Item nativeItem `json:"item"`
		}
		if s.decodeEvent(event, &n, false) {
			complete := event.Method == "item/completed"
			// agentMessage has no wire status. Only live lifecycle evidence can
			// identify streaming; a recovered in-progress turn may contain old commentary.
			if !complete && n.Item.Type == "agentMessage" {
				n.Item.Status = "inProgress"
			}
			if n.Item.Type == "contextCompaction" {
				s.usage, s.usageTotal = api.ContextUsage{}, 0
				s.usageReason = "native_compaction"
			}
			s.applyItem(target.ThreadID, target.TurnID, n.Item, complete)
			if complete {
				s.trackWorkerActivity(n.Item)
				if n.Item.Status == "failed" {
					s.logEvent(event, "tool_failed", "native tool failed; execution remains runtime-owned")
				}
			}
		}
	case "item/agentMessage/delta", "item/plan/delta", "item/commandExecution/outputDelta":
		var n struct {
			Delta string `json:"delta"`
		}
		if !s.decodeEvent(event, &n, false) {
			return
		}
		key := opaque(target.TurnID, target.ItemID)
		item := s.nativeItems[key]
		if terminal(item.Status) || terminal(s.runs[target.TurnID]) {
			return
		}
		if event.Method == "item/commandExecution/outputDelta" {
			if item.ID != "" {
				item.Output += n.Delta
				// Retain identities and current activity only; raw tool data belongs to Runtime.
				item.Arguments, item.Result, item.Error = nil, nil, nil
				item.Output = ""
				boundChangeDiffs(item.Changes)
				s.nativeItems[key] = item
			}
			return
		}
		item.ID, item.Type = target.ItemID, "agentMessage"
		item.Status = "inProgress"
		if event.Method == "item/plan/delta" {
			item.Type = "plan"
		}
		item.Text += n.Delta
		s.applyItem(target.ThreadID, target.TurnID, item, false)
	case "item/mcpToolCall/progress":
		var n struct {
			Message string `json:"message"`
		}
		if s.decodeEvent(event, &n, false) {
			if index, ok := s.items[opaque(target.TurnID, target.ItemID)]; ok {
				s.state.Items[index].Details = n.Message
			}
		}
	case "serverRequest/resolved":
		var n struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if !s.decodeEvent(event, &n, true) {
			return
		}
		id := s.promptHandles[string(n.RequestID)]
		if p, ok := s.prompts[id]; ok {
			p.nativeResolved = true
			p.view.Resolution = resolvedDecision(p)
			s.resolvePrompt(id, p)
		}
	case "error":
		var n struct {
			Error     turnError `json:"error"`
			WillRetry bool      `json:"willRetry"`
		}
		if !s.decodeEvent(event, &n, true) {
			return
		}
		s.logEvent(event, "turn_error", diagnosticlog.Reason(n.Error.Message))
		if n.WillRetry {
			if capacity, _ := capacityErrorInfo(n.Error.Message, n.Error.Info); capacity {
				s.state.Message = nativeCapacityWaitMessage
			}
			return
		} // Native retry is not a request for user action.
		if n.Error.Message != "" {
			s.applyFailure(n.Error)
		}
		s.state.Phase = "failed"
	case "thread/closed", "thread/deleted":
		s.bound = false
		s.state.Connection = "offline"
		s.state.Phase = "unknown"
		s.state.Message = "对话已关闭，请重新连接"
	case "account/updated":
		s.invalidateSample()
		s.predictionGeneration++
		s.predictionAccount = ""
		s.binding.Prediction = nil
		if s.state.Connection == "login" {
			s.state.Message = "账户状态已更新，请重新连接"
		}
	}
}

func (s *Session) rejectRequest(event Notification) {
	s.logEvent(event, "server_request_rejected", "unsupported, invalid or stale native request; no authority granted")
	c := s.client
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = c.rpc.respond(ctx, event.RequestID, event.Sequence, nil, &NativeError{Code: -32601, Message: "Client method is not implemented"})
	}()
}
